package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestRestartedHostRejectsPriorFileTransferAndConfirmationIDs(t *testing.T) {
	operator := WithLocalOperator(t.Context())
	start := func() (*Application, string, string, string) {
		t.Helper()
		a, terminal := newSerialTestApplication(t)
		lease, err := a.AcquireLease(operator, terminal.ID(), "test-owner", LeaseTypeFileTransfer)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := a.ReleaseLease(context.WithoutCancel(operator), terminal.ID(), "test-owner"); err != nil {
				t.Error(err)
			}
		})
		prompt, err := a.BeginFileTransferCancel(operator, terminal.ID())
		if err != nil || !prompt.Active {
			t.Fatal(prompt, err)
		}
		return a, terminal.ID(), lease.TransferID, prompt.RequestID
	}
	_, _, previousLease, previousPrompt := start()
	a, target, currentLease, currentPrompt := start()
	if currentLease == previousLease {
		t.Error("two Hosts issued the same file lease ID")
	}
	if err := a.ReportFileTransferEvent(operator, target, "test-owner", previousLease, session.EventFileTransferProgress, "user", nil); !errors.Is(err, ErrFileTransferIDMismatch) {
		t.Errorf("previous Host's progress reached the current transfer: %v", err)
	}
	if _, err := a.ResolveFileTransferCancel(operator, target, previousPrompt, false); !errors.Is(err, ErrFileTransferCancelRequest) {
		t.Errorf("previous Host's prompt changed the current transfer: %v", err)
	}
	if _, err := a.ResolveFileTransferCancel(operator, target, currentPrompt, false); err != nil {
		t.Fatal(err)
	}
}

func TestFileTransferConfirmationRequiresCurrentManagementAndOriginalRegistration(t *testing.T) {
	a, _, _ := instanceFixture(t)
	operator := WithLocalOperator(t.Context())
	writer := controlTestClient(t, a, "writer", "agent")
	human := controlTestClient(t, a, "operator", "user")
	idle, err := a.SessionControl(writer, "board")
	if err != nil {
		t.Fatal(err)
	}
	lease, err := a.AcquireLease(WithControlProof(writer, controlProof(idle)), "board", "owner", LeaseTypeFileTransfer)
	if err != nil {
		t.Fatal(err)
	}
	writer = WithControlProof(writer, lease.Control)
	human = WithControlProof(human, lease.Control)
	for _, denied := range []context.Context{t.Context(), writer, WithClientAccess(human, ClientAccess{Write: true}), WithControlProof(human, controlProof(idle))} {
		if _, err := a.BeginFileTransferCancel(denied, "board"); err == nil {
			t.Fatal("unadmitted caller paused the file task")
		}
	}
	if _, err := a.FileTransferCheckpoint(t.Context(), "board", "owner"); err == nil {
		t.Fatal("anonymous checkpoint accepted")
	}
	if _, err := a.FileTransferCheckpoint(human, "board", "owner"); err == nil {
		t.Fatal("another instance used the file owner's checkpoint")
	}
	if action, err := a.FileTransferCheckpoint(writer, "board", "owner"); err != nil || action != FileTransferContinue {
		t.Fatal(action, err)
	}
	target, err := a.transferConfirmationTarget(human, "board")
	if err != nil {
		t.Fatal(err)
	}
	request, err := a.BeginFileTransferCancel(human, "board")
	if err != nil || !request.Active {
		t.Fatal(request, err)
	}
	if _, err := a.ResolveFileTransferCancel(writer, "board", request.RequestID, false); err == nil {
		t.Fatal("file writer resolved a management decision")
	}
	if _, err := a.ResolveFileTransferCancel(human, "board", request.RequestID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CloseSession(operator, "board"); err != nil {
		t.Fatal(err)
	}
	next := newFakeConnectedSession("board")
	if err := next.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.Register(next); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AcquireLease(operator, "board", "owner", LeaseTypeFileTransfer); err != nil {
		t.Fatal(err)
	}
	if _, err := a.leases.beginFileTransferCancel(target); !errors.Is(err, ErrSessionNotFound) {
		t.Fatal("queued confirmation reached replacement", err)
	}
	if action, err := a.FileTransferCheckpoint(operator, "board", "owner"); err != nil || action != FileTransferContinue {
		t.Fatal(action, err)
	}
	if err := a.ReleaseLease(operator, "board", "owner"); err != nil {
		t.Fatal(err)
	}
}

func TestFileTransferConfirmationExpiresWhileOwnerRenews(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, terminal := newSerialTestApplication(t)
		lease, err := a.AcquireLease(WithLocalOperator(t.Context()), terminal.ID(), "owner", LeaseTypeFileTransfer)
		if err != nil {
			t.Fatal(err)
		}
		request, err := a.BeginFileTransferCancel(WithLocalOperator(t.Context()), terminal.ID())
		if err != nil {
			t.Fatal(err)
		}
		control := a.leases.fileTransfers[terminal.ID()]
		done := make(chan FileTransferControlAction, 1)
		go func() {
			action, err := a.FileTransferCheckpoint(WithLocalOperator(t.Context()), terminal.ID(), "owner")
			if err != nil {
				t.Error(err)
			}
			done <- action
		}()
		synctest.Wait()
		// The initiating client sends nothing else, including no disconnect.
		for range 3 {
			time.Sleep(10 * time.Second)
			if _, err := a.RenewLease(WithLocalOperator(t.Context()), terminal.ID(), "owner"); err != nil {
				t.Fatal(err)
			}
		}
		if action := <-done; action != FileTransferContinue {
			t.Fatalf("action = %q", action)
		}
		if control.confirmationTimer != nil || control.requestID != "" {
			t.Fatal("expired confirmation retained resources")
		}
		if terminal.State() != session.StateOpen {
			t.Fatal("confirmation timeout closed Session")
		}
		current, ok := a.leases.status(terminal.ID())
		if !ok || current.TransferID != lease.TransferID {
			t.Fatal("confirmation timeout replaced or released lease")
		}
		if _, err := a.ResolveFileTransferCancel(WithLocalOperator(t.Context()), terminal.ID(), request.RequestID, true); !errors.Is(err, ErrFileTransferCancelRequest) {
			t.Fatalf("late answer: %v", err)
		}
		if _, err := a.WriteSession(WithLocalOperator(context.Background()), terminal.ID(), session.WriteRequest{Actor: session.ActorUser, Data: []byte("blocked")}); !errors.Is(err, ErrSessionBusy) {
			t.Fatalf("ordinary write: %v", err)
		}
		if _, err := a.WriteSessionWithLease(WithLocalOperator(context.Background()), terminal.ID(), "owner", session.WriteRequest{Actor: session.ActorSystem, Data: []byte("next block")}); err != nil {
			t.Fatal(err)
		}
		if _, err := a.CloseSession(WithLocalOperator(t.Context()), terminal.ID()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestFileTransferConfirmationDecisionStopsTimer(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "decline", true: "accept"}[cancel], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, request, control := newConfirmationTest(t)
				result := make(chan FileTransferCancelResolution, 1)
				go func() {
					r, err := c.resolveFileTransferCancel(context.Background(), confirmationFixtureTarget("s"), request.RequestID, cancel)
					if err != nil {
						t.Error(err)
					}
					result <- r
				}()
				synctest.Wait()
				if control.confirmationTimer != nil {
					t.Fatal("decision retained timer")
				}
				time.Sleep(FileTransferCancelConfirmationTimeout)
				c.expireFileTransferConfirmation("s", control, request.RequestID)
				action, err := c.fileTransferCheckpoint(context.Background(), confirmationFixtureTarget("s"), clientLeaseOwner("owner"))
				want := FileTransferContinue
				if cancel {
					want = FileTransferCancel
				}
				if err != nil || action != want {
					t.Fatalf("checkpoint = %q, %v", action, err)
				}
				if _, _, _, err := c.release("s", "", "owner", nil); err != nil {
					t.Fatal(err)
				}
				resolution := <-result
				if cancel && resolution.State != "cancelled" || !cancel && resolution.State != "resumed" {
					t.Fatalf("resolution = %#v", resolution)
				}
				if len(c.fileTransfers) != 0 {
					t.Fatal("finished transfer retained control")
				}
			})
		})
	}
}

func TestFileTransferConfirmationEndsWhenOriginalRegistrationIsRemoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, request, control := newConfirmationTest(t)
		done := make(chan error, 1)
		go func() {
			_, err := c.resolveFileTransferCancel(t.Context(), confirmationFixtureTarget("s"), request.RequestID, true)
			done <- err
		}()
		synctest.Wait()
		if control.state != "cancelled" {
			t.Fatal(control.state)
		}
		c.removeRegistration("s", "")
		if err := <-done; !errors.Is(err, ErrSessionNotFound) {
			t.Fatal("removal was reported as confirmed cleanup", err)
		}
	})
}

// Coordinator-only fixtures create their lease with an empty registration.
func confirmationFixtureTarget(id string) transferLeaseTarget {
	return transferLeaseTarget{sessionID: id, check: func() error { return nil }}
}

// newConfirmationTest uses a long lease to isolate the confirmation deadline.
// Call from a synctest bubble so no wall-clock wait is needed.
func newConfirmationTest(t *testing.T) (*leaseCoordinator, FileTransferCancelRequest, *fileTransferControl) {
	t.Helper()
	c := newLeaseCoordinatorWithTTL(time.Hour)
	if _, err := c.acquire("s", "owner", LeaseTypeFileTransfer); err != nil {
		t.Fatal(err)
	}
	r, err := c.beginFileTransferCancel(confirmationFixtureTarget("s"))
	if err != nil {
		t.Fatal(err)
	}
	return c, r, c.fileTransfers["s"]
}

func TestFileTransferConfirmationDeadlineDoesNotDependOnTimerScheduling(t *testing.T) {
	for _, entry := range []string{"begin", "resolve", "checkpoint"} {
		t.Run(entry, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, old, control := newConfirmationTest(t)
				control.confirmationTimer.Stop() // simulate a delayed callback
				time.Sleep(FileTransferCancelConfirmationTimeout)
				switch entry {
				case "begin":
					next, err := c.beginFileTransferCancel(confirmationFixtureTarget("s"))
					if err != nil || next.RequestID == old.RequestID {
						t.Fatalf("begin = %#v, %v", next, err)
					}
					c.expireFileTransferConfirmation("s", control, old.RequestID)
					if control.state != "confirming" || control.requestID != next.RequestID {
						t.Fatal("old timer changed next request")
					}
				case "resolve":
					if _, err := c.resolveFileTransferCancel(context.Background(), confirmationFixtureTarget("s"), old.RequestID, true); !errors.Is(err, ErrFileTransferCancelRequest) {
						t.Fatalf("late answer = %v", err)
					}
				case "checkpoint":
					if action, err := c.fileTransferCheckpoint(context.Background(), confirmationFixtureTarget("s"), clientLeaseOwner("owner")); action != FileTransferContinue || err != nil {
						t.Fatalf("checkpoint = %q, %v", action, err)
					}
				}
				if _, err := c.resolveFileTransferCancel(context.Background(), confirmationFixtureTarget("s"), old.RequestID, true); !errors.Is(err, ErrFileTransferCancelRequest) {
					t.Fatalf("old answer = %v", err)
				}
				c.remove("s")
			})
		})
	}
}

func TestFileTransferConfirmationOldRequestCannotAffectReplacementTransfer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, old, control := newConfirmationTest(t)
		done := make(chan error, 1)
		go func() {
			_, err := c.fileTransferCheckpoint(context.Background(), confirmationFixtureTarget("s"), clientLeaseOwner("owner"))
			done <- err
		}()
		synctest.Wait()
		if _, _, _, err := c.release("s", "", "owner", nil); err != nil {
			t.Fatal(err)
		}
		// Reuse the same owner as well as ID: the waiting call must remain
		// bound to its original TransferID, not join the new operation.
		if _, err := c.acquire("s", "owner", LeaseTypeFileTransfer); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		next, err := c.beginFileTransferCancel(confirmationFixtureTarget("s"))
		if err != nil {
			t.Fatal(err)
		}
		if err := <-done; !errors.Is(err, ErrLeaseNotOwned) {
			t.Fatalf("old checkpoint = %v", err)
		}
		time.Sleep(FileTransferCancelConfirmationTimeout - time.Second)
		c.expireFileTransferConfirmation("s", control, old.RequestID)
		if _, err := c.resolveFileTransferCancel(context.Background(), confirmationFixtureTarget("s"), old.RequestID, true); !errors.Is(err, ErrFileTransferCancelRequest) {
			t.Fatalf("old answer = %v", err)
		}
		if c.fileTransfers["s"].requestID != next.RequestID {
			t.Fatal("replacement request changed")
		}
		c.remove("s")
	})
}

func TestFileTransferConfirmationConcurrentDecisionAndExpiry(t *testing.T) {
	for _, offset := range []time.Duration{-time.Nanosecond, 0} {
		synctest.Test(t, func(t *testing.T) {
			c, request, control := newConfirmationTest(t)
			control.confirmationTimer.Stop()
			time.Sleep(FileTransferCancelConfirmationTimeout + offset)
			// A cancelled wait context lets resolve return after applying the
			// decision, without needing a release in the racing goroutines.
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			start := make(chan struct{})
			var wg sync.WaitGroup
			for range 16 {
				wg.Go(func() { <-start; c.expireFileTransferConfirmation("s", control, request.RequestID) })
				wg.Go(func() {
					<-start
					_, _ = c.resolveFileTransferCancel(ctx, confirmationFixtureTarget("s"), request.RequestID, true)
				})
			}
			close(start)
			wg.Wait()
			want := "running"
			if offset < 0 {
				want = "cancelled"
			}
			if control.state != want || control.confirmationTimer != nil {
				t.Fatalf("state = %q, timer = %v", control.state, control.confirmationTimer)
			}
			c.remove("s")
		})
	}
}

func TestFileTransferConfirmationConcurrentBeginHasOneWinner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newLeaseCoordinatorWithTTL(time.Hour)
		if _, err := c.acquire("s", "owner", LeaseTypeFileTransfer); err != nil {
			t.Fatal(err)
		}
		results := make(chan error, 16)
		for range 16 {
			go func() { _, err := c.beginFileTransferCancel(confirmationFixtureTarget("s")); results <- err }()
		}
		winners := 0
		for range 16 {
			err := <-results
			if err == nil {
				winners++
			} else if !errors.Is(err, ErrFileTransferCancelPending) {
				t.Fatal(err)
			}
		}
		if winners != 1 {
			t.Fatalf("winners = %d", winners)
		}
		c.remove("s")
	})
}

func TestFileTransferConfirmationTerminalCleanup(t *testing.T) {
	for _, end := range []string{"complete", "close", "lease-expiry", "recovery-unconfirmed"} {
		t.Run(end, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, terminal := newSerialTestApplication(t)
				a.leases.ttl = time.Hour
				if end == "lease-expiry" {
					a.leases.ttl = time.Second
				}
				if _, err := a.AcquireLease(WithLocalOperator(t.Context()), terminal.ID(), "owner", LeaseTypeFileTransfer); err != nil {
					t.Fatal(err)
				}
				request, err := a.BeginFileTransferCancel(WithLocalOperator(t.Context()), terminal.ID())
				if err != nil {
					t.Fatal(err)
				}
				control := a.leases.fileTransfers[terminal.ID()]
				done := make(chan error, 1)
				go func() {
					_, err := a.FileTransferCheckpoint(WithLocalOperator(t.Context()), terminal.ID(), "owner")
					done <- err
				}()
				synctest.Wait()
				switch end {
				case "complete":
					if err := a.ReleaseLease(WithLocalOperator(t.Context()), terminal.ID(), "owner"); err != nil {
						t.Fatal(err)
					}
				case "close":
					if _, err := a.CloseSession(WithLocalOperator(t.Context()), terminal.ID()); err != nil {
						t.Fatal(err)
					}
				case "lease-expiry":
					time.Sleep(time.Second)
				case "recovery-unconfirmed":
					adapter := &leasedRecoverySession{app: a, terminal: terminal}
					err := (&fileProtocol{terminal: adapter}).recoveryError(ErrFileTransferProtocol)
					if !errors.Is(err, ErrFileTransferRecoveryUnconfirmed) {
						t.Fatal(err)
					}
				}
				if err := <-done; !errors.Is(err, ErrLeaseNotOwned) {
					t.Fatalf("terminal checkpoint = %v", err)
				}
				synctest.Wait()
				if control.confirmationTimer != nil {
					t.Fatal("terminal state retained timer")
				}
				time.Sleep(FileTransferCancelConfirmationTimeout)
				a.leases.expireFileTransferConfirmation(terminal.ID(), control, request.RequestID)
				if _, err := a.RenewLease(WithLocalOperator(t.Context()), terminal.ID(), "owner"); err == nil {
					t.Fatal("timeout restored lease")
				}
				if end == "complete" {
					r, err := a.ResolveFileTransferCancel(WithLocalOperator(t.Context()), terminal.ID(), request.RequestID, true)
					if err != nil || r.State != "completed" {
						t.Fatalf("completed answer = %#v, %v", r, err)
					}
				} else if terminal.State() != session.StateClosed {
					t.Fatal("timeout reopened Session")
				}
				_, _ = a.CloseSession(WithLocalOperator(t.Context()), terminal.ID())
				_, _ = a.CloseSession(WithLocalOperator(t.Context()), terminal.ID())
			})
		})
	}
}

func TestFileTransferConfirmationCompletedPromptCanCloseWithoutDoubleCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, control := newConfirmationTest(t)
		if _, _, _, err := c.release("s", "", "owner", nil); err != nil {
			t.Fatal(err)
		}
		c.remove("s")
		c.remove("s")
		if control.confirmationTimer != nil || len(c.fileTransfers) != 0 {
			t.Fatal("close retained confirmation")
		}
	})
}

func TestCompletedTransferConfirmationSurvivesNextTerminalLease(t *testing.T) {
	for _, end := range []string{"release", "expire"} {
		t.Run(end, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, request, _ := newConfirmationTest(t)
				if _, _, _, err := c.release("s", "", "owner", nil); err != nil {
					t.Fatal(err)
				}
				lease, err := c.acquire("s", "next", LeaseTypeTerminal)
				if err != nil {
					t.Fatal(err)
				}
				if end == "release" {
					if _, _, _, err := c.release("s", "", "next", nil); err != nil {
						t.Fatal(err)
					}
				} else {
					time.Sleep(time.Until(lease.ExpiresAt))
					synctest.Wait()
				}
				if _, active := c.status("s"); active {
					t.Fatal("successor terminal lease still active")
				}
				result, err := c.resolveFileTransferCancel(t.Context(), confirmationFixtureTarget("s"), request.RequestID, true)
				if err != nil || result.State != "completed" {
					t.Fatalf("original transfer outcome: %+v, %v", result, err)
				}
			})
		})
	}
}

func TestFileTransferConfirmationTimeoutCannotBypassOverdueLeaseTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, terminal := newSerialTestApplication(t)
		if _, err := a.AcquireLease(WithLocalOperator(t.Context()), terminal.ID(), "owner", LeaseTypeFileTransfer); err != nil {
			t.Fatal(err)
		}
		if _, err := a.BeginFileTransferCancel(WithLocalOperator(t.Context()), terminal.ID()); err != nil {
			t.Fatal(err)
		}
		a.leases.mu.Lock()
		a.leases.stopExpiryLocked(terminal.ID()) // the confirmation timer fires first
		a.leases.mu.Unlock()
		done := make(chan error, 1)
		go func() {
			_, err := a.FileTransferCheckpoint(WithLocalOperator(t.Context()), terminal.ID(), "owner")
			done <- err
		}()
		synctest.Wait()
		time.Sleep(FileTransferCancelConfirmationTimeout)
		if err := <-done; !errors.Is(err, ErrLeaseNotOwned) {
			t.Fatalf("overdue lease resumed: %v", err)
		}
		synctest.Wait()
		if terminal.State() != session.StateClosed {
			t.Fatal("overdue lease did not follow task A closure")
		}
		if _, err := a.WriteSession(WithLocalOperator(context.Background()), terminal.ID(), session.WriteRequest{Actor: session.ActorUser, Data: []byte("blocked")}); !errors.Is(err, ErrSessionNotFound) {
			t.Fatalf("timeout reopened writing: %v", err)
		}
	})
}

func TestFileTransferConfirmationDecisionExpiryAndEndRace(t *testing.T) {
	for _, end := range []string{"release", "close"} {
		for _, offset := range []time.Duration{-time.Nanosecond, 0} {
			synctest.Test(t, func(t *testing.T) {
				c, request, control := newConfirmationTest(t)
				control.confirmationTimer.Stop()
				time.Sleep(FileTransferCancelConfirmationTimeout + offset)
				start := make(chan struct{})
				var wg sync.WaitGroup
				wg.Go(func() { <-start; c.expireFileTransferConfirmation("s", control, request.RequestID) })
				wg.Go(func() {
					<-start
					_, _ = c.resolveFileTransferCancel(context.Background(), confirmationFixtureTarget("s"), request.RequestID, true)
				})
				wg.Go(func() {
					<-start
					if end == "release" {
						if _, _, _, err := c.release("s", "", "owner", nil); err != nil {
							t.Error(err)
						}
					} else {
						c.remove("s")
					}
				})
				close(start)
				wg.Wait()
				if control.confirmationTimer != nil {
					t.Fatal("racing terminal path retained timer")
				}
				if _, err := c.fileTransferCheckpoint(context.Background(), confirmationFixtureTarget("s"), clientLeaseOwner("owner")); !errors.Is(err, ErrLeaseNotOwned) {
					t.Fatalf("racing end resumed transfer: %v", err)
				}
				c.remove("s")
			})
		}
	}
}

func TestFileTransferConfirmationWakeRechecksSessionLifecycle(t *testing.T) {
	for _, end := range []string{"stream-closed", "removal-before-channel-close"} {
		t.Run(end, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, terminal := newSerialTestApplication(t)
				a.leases.ttl = time.Hour
				lease, err := a.AcquireLease(WithLocalOperator(t.Context()), terminal.ID(), "owner", LeaseTypeFileTransfer)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := a.BeginFileTransferCancel(WithLocalOperator(t.Context()), terminal.ID()); err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				go func() {
					_, err := a.FileTransferCheckpoint(WithLocalOperator(t.Context()), terminal.ID(), "owner")
					done <- err
				}()
				synctest.Wait()
				want := session.ErrNotOpen
				if end == "stream-closed" {
					_ = terminal.Close()
				} else {
					// Model CloseSession between Manager removal and Channel.Close.
					_, _ = a.manager.Remove(terminal.ID())
					want = ErrSessionNotFound
				}
				time.Sleep(FileTransferCancelConfirmationTimeout)
				if err := <-done; !errors.Is(err, want) {
					t.Fatalf("closed Session checkpoint = %v, want %v", err, want)
				}
				a.leases.removeRegistration(terminal.ID(), lease.sessionReference)
				_ = terminal.Close()
			})
		})
	}
}
