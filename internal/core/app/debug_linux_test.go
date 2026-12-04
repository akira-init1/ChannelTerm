package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/debugger"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestManagedDebugRejectsRootBeforeSetup(t *testing.T) {
	if os.Getuid() != 0 && os.Geteuid() != 0 {
		t.Skip("run in an unprivileged user namespace mapped to UID 0")
	}
	r := &debugRun{token: "00112233445566778899aabb"}
	if err := r.validateStart(); err == nil || !strings.Contains(err.Error(), "non-root Host") {
		t.Fatal("root Host proceeded to target validation", err)
	}
	// Exercise a root Bash independently of the Host check. No TTY or
	// debugger is needed to reject this shell before terminal setup.
	cmd := exec.Command("bash", "--noprofile", "--norc", "-c", "stty() { echo unexpected-tty-setup; }; "+r.bootstrap())
	output, err := cmd.CombinedOutput()
	if err != nil || string(output) != "\x1d\x1c"+r.token+":UNSUPPORTED\x1c\x1d" {
		t.Fatalf("root shell rejection: %q, %v", output, err)
	}
}

func TestDebugCommandsPreserveBashHistory(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is unavailable")
	}
	const token = "00112233445566778899aabb"
	r := &debugRun{dir: t.TempDir(), token: token}
	if err := os.WriteFile(filepath.Join(r.dir, "identity"), []byte("wrong-identity"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []struct{ name, setup string }{
		{"normal", ":"},
		{"ignore-space", "HISTCONTROL=ignorespace"},
		{"ignore-command", "HISTIGNORE='*history*'"},
		{"disabled", "set +o history"},
		{"timestamps", "HISTTIMEFORMAT='%F %T '"},
	} {
		for _, command := range []struct {
			name, setup, text string
			marker            bool
		}{
			// Abort before starting a server: these cases isolate bootstrap history
			// cleanup from GDB and exercise two startup error paths.
			{"bootstrap-stty-error", "stty() { return 1; }", r.bootstrap() + "\n", false},
			{"bootstrap-identity-error", "stty() { printf '1:2:3'; }", r.bootstrap() + "\n", false},
			{"shell-probe", ":", debugShellProbeCommand(token), true},
		} {
			t.Run(mode.name+"/"+command.name, func(t *testing.T) {
				historyPath := filepath.Join(t.TempDir(), "history")
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, bash, "--noprofile", "--norc", "-i")
				cmd.Env = append(os.Environ(), "HISTFILE=/dev/null", "HISTSIZE=100", "HISTCONTROL=", "HISTIGNORE=", "HISTTIMEFORMAT=", "PS1=", "PS2=")
				cmd.Stdin = strings.NewReader(command.setup + "\nhistory -c\n" + mode.setup + "\necho USER_BEFORE_DEBUG\n" + command.text + "echo USER_AFTER_DEBUG\nhistory -w " + quoteTerminalCommand(historyPath) + "\nexit 0\n")
				output, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("Bash: %v, output=%q", err, output)
				}
				history, err := os.ReadFile(historyPath)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(history), token[:12]) || strings.Contains(string(history), "history -d") {
					t.Fatalf("debug command retained in history: %s", history)
				}
				want := []string{"echo USER_BEFORE_DEBUG\n", "echo USER_AFTER_DEBUG\n"}
				if mode.name == "disabled" {
					want = []string{"set +o history\n"}
				}
				for _, line := range want {
					if !strings.Contains(string(history), line) {
						t.Fatalf("user history lost %q: %s", line, history)
					}
				}
				if got := bytes.Contains(output, []byte("\x1e\x1f"+token+"\x1f\x1e")); got != command.marker {
					t.Fatalf("shell response=%t, want %t; output=%q", got, command.marker, output)
				}
			})
		}
	}
}

func TestDebugSocketAuthenticatesExactLocalProcess(t *testing.T) {
	dir, e := os.MkdirTemp("", "ct-peer-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	listener, e := net.Listen("unix", filepath.Join(dir, "rsp"))
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	conn, e := net.Dial("unix", listener.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	peer, e := listener.Accept()
	if e != nil {
		t.Fatal(e)
	}
	defer peer.Close()
	if e = authenticateDebugPeer(peer, os.Getpid()+1); e == nil {
		t.Fatal("different PID authenticated")
	}
	if e = authenticateDebugPeer(peer, os.Getpid()); e != nil {
		t.Fatal(e)
	}
}
func TestDebugServerPIDFileRejectsReusedIdentity(t *testing.T) {
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "server.pid"), []byte("1 invalid-start-time"), 0600); e != nil {
		t.Fatal(e)
	}
	r := &debugRun{dir: dir}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if e := r.openServer(ctx); e == nil || r.server != nil {
		t.Fatalf("stale PID trusted: %v", e)
	}
}

const fixtureDebugID = "DBG-0123456789abcdef01234567"

func simulatedDebugRun(t *testing.T) *debugRun {
	t.Helper()
	return simulatedDebugRunWithReply(t, "^done")
}

func simulatedDebugRunWithReply(t *testing.T, reply string) *debugRun {
	t.Helper()
	manager := session.NewManager()
	terminal := newFakeConnectedSession("simulated-debug")
	if e := terminal.Connect(context.Background()); e != nil {
		t.Fatal(e)
	}
	if e := manager.Register(terminal); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { manager.Close() })
	a, e := New(Dependencies{Manager: manager})
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "fake-mi")
	if e = os.WriteFile(path, []byte("#!/bin/sh\nwhile IFS= read -r line;do printf '%s\\n' \"$line\" >> \"$0.log\";token=${line%%-*};printf '%s%s\\n' \"$token\" "+quoteTerminalCommand(reply)+";done\n"), 0700); e != nil {
		t.Fatal(e)
	}
	client, e := debugger.Start(path, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(client.Close)
	r := &debugRun{principal: resultOwner{local: true}, gdbPath: path, app: a, terminal: terminal, owner: "internal-owner", id: fixtureDebugID, token: "fixture", state: "stopped", client: client, changed: make(chan struct{}), finished: make(chan struct{}), expires: time.Now().Add(time.Minute), touched: true, shellUnconfirmed: true}
	r.protocol = &terminalCommandProtocol{terminal: terminal, token: r.token}
	a.debug.runs = map[string]*debugRun{r.id: r}
	ref, _ := manager.Reference(terminal.ID())
	lease, e := a.acquireSessionLease(WithLocalOperator(t.Context()), terminal, ref, r.owner, LeaseTypeDebug, nil)
	if e != nil {
		t.Fatal(e)
	}
	r.reference = lease.sessionReference
	return r
}

func recordDebugFixture(t *testing.T, r *debugRun) {
	t.Helper()
	r.app.interruptions.Directory = t.TempDir()
	var err error
	r.interruption, err = openTaskRecord(t.Context(), r.app.interruptions, r.id)
	if err != nil {
		t.Fatal(err)
	}
}

func checkDebugRecord(t *testing.T, r *debugRun, unknown bool) {
	t.Helper()
	store := r.app.interruptions
	rows, err := store.List(t.Context())
	if err != nil || r.status().RecordWarning != "" {
		t.Fatal("journal cleanup", err, r.status().RecordWarning)
	}
	if unknown {
		if len(rows) != 1 || rows[0].ID != r.id || rows[0].State != "interrupted" || rows[0].DeviceOutcome != "unknown" {
			t.Fatal("missing interrupted debugger", rows)
		}
		if err := store.Acknowledge(t.Context(), r.id); err != nil {
			t.Fatal("marker remains locked after cleanup", err)
		}
	}
	if _, err := os.Stat(filepath.Join(store.Directory, r.id+".pending")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected pending record", err)
	}
}

func TestDebugBootstrapWriteFailureRecordsDeviceOutcome(t *testing.T) {
	for _, tc := range []struct {
		name     string
		accepted int
	}{{"zero", 0}, {"prefix", 2}, {"all", 8}} {
		t.Run(tc.name, func(t *testing.T) {
			a, original := newSerialTestApplication(t)
			_, _ = a.manager.Remove(original.ID())
			terminal := interruptedCommandWrite{original, tc.accepted}
			if err := a.manager.Register(terminal); err != nil {
				t.Fatal(err)
			}
			ref, _ := a.manager.Reference(terminal.ID())
			ctx := WithLocalOperator(t.Context())
			r := &debugRun{app: a, terminal: terminal, reference: ref, id: fixtureDebugID, owner: "fixture", changed: make(chan struct{}), finished: make(chan struct{})}
			if _, err := a.acquireSessionLease(ctx, terminal, ref, r.owner, LeaseTypeDebug, nil); err != nil {
				t.Fatal(err)
			}
			recordDebugFixture(t, r)
			err := r.writeShellCommand(ctx, "fixture\n")
			if !errors.Is(err, io.ErrClosedPipe) || len(original.writtenData()) != tc.accepted {
				t.Fatal("fixture write", err, len(original.writtenData()))
			}
			r.fail("setup", err)
			checkDebugRecord(t, r, tc.accepted > 0)
		})
	}
}

func TestDebugWithdrawalDuringInterruptDetachesWithoutTerminating(t *testing.T) {
	r := simulatedDebugRun(t)
	r.request.Owner = "test-owner"
	r.state = "running"
	recordDebugFixture(t, r)
	terminal := r.terminal.(*fakeConnectedSession)
	terminal.emitOutput([]byte("\x1d\x1cfixture:0\x1c\x1d"))
	probe := regexp.MustCompile("'([0-9a-f]{12})''([0-9a-f]{12})'")
	terminal.onWrite = func(q session.WriteRequest) {
		m := probe.FindSubmatch(q.Data)
		if len(m) == 3 {
			terminal.emitOutput([]byte("\x1e\x1f" + string(m[1]) + string(m[2]) + "\x1f\x1e"))
		}
	}

	// Exercise the same endpoint publication that fences authenticated MCP
	// requests. Reopening the endpoint must not revive the in-flight stop.
	if err := r.app.releaseTaskLease(terminal, r.reference, r.owner); err != nil {
		t.Fatal(err)
	}
	agent := controlTestClient(t, r.app, fixtureWriterID, "agent")
	idle, err := r.app.SessionControl(WithLocalOperator(t.Context()), terminal.ID())
	if err != nil {
		t.Fatal(err)
	}
	lease, err := r.app.acquireSessionLease(WithControlProof(agent, controlProof(idle)), terminal, r.reference, r.owner, LeaseTypeDebug, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithControlProof(agent, lease.Control)
	r.principal, _ = resultOwnerFromContext(ctx)
	r.clientIdentity = ClientIdentityFromContext(ctx)
	r.connection = r.app.connectionFor(r.reference)
	done := make(chan error, 1)
	go func() {
		_, err := r.app.StopDebug(ctx, r.id, r.request.Owner, true)
		done <- err
	}()
	for deadline := time.Now().Add(3 * time.Second); ; {
		transcript, _ := os.ReadFile(r.gdbPath + ".log")
		if bytes.Contains(transcript, []byte("-exec-interrupt")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("GDB did not receive the interrupt")
		}
		time.Sleep(time.Millisecond)
	}
	// Release the simulated stop event only after the request loses authority.
	r.app.applyConnectionPolicy(r.connection, true)
	r.app.applyConnectionPolicy(r.connection, false)
	r.record(debugger.Record{Kind: "*", Class: "stopped"})
	select {
	case err := <-done:
		if !errors.Is(err, ErrManualOnly) {
			t.Fatal("termination request after withdrawal", err)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("recovery did not finish")
	}
	transcript, err := os.ReadFile(r.gdbPath + ".log")
	if err != nil || !bytes.Contains(transcript, []byte("-target-detach")) || bytes.Contains(transcript, []byte("kill")) {
		t.Fatalf("termination must give way to detach: %q, %v", transcript, err)
	}
	if r.status().State != "closed" || terminal.closed {
		t.Fatal("shell restoration was not verified", r.status())
	}
	checkDebugRecord(t, r, false)
}

// Exercise worker retirement independently of public target admission. Even a
// withdrawn credential must allow its original worker to detach and prove recovery.
func TestManagedDebugWorkerRetiresAfterVerifiedDetach(t *testing.T) {
	r := simulatedDebugRun(t)
	recordDebugFixture(t, r)
	terminal := r.terminal.(*fakeConnectedSession)
	terminal.emitOutput([]byte("\x1d\x1cfixture:0\x1c\x1d"))
	pattern := regexp.MustCompile("'([0-9a-f]{12})''([0-9a-f]{12})'")
	terminal.onWrite = func(q session.WriteRequest) {
		if m := pattern.FindSubmatch(q.Data); len(m) == 3 {
			terminal.emitOutput([]byte("\x1e\x1f" + string(m[1]) + string(m[2]) + "\x1f\x1e"))
		}
	}
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	identity, token, err := store.AddAgent("test", "debug lifetime")
	if err != nil {
		t.Fatal(err)
	}
	host := NewHostCredentials(store)
	request, release, err := host.Authenticate(t.Context(), token)
	if err != nil || request == nil {
		t.Fatal("credential authentication", err)
	}
	defer release()
	if err := r.retainCredential(requestCredentialUse(request)); err != nil {
		t.Fatal(err)
	}
	release()
	go r.monitor()
	rotated, err := host.ManageAgent(transferOperator(t.Context()), AgentRequest{Action: "rotate", ID: identity.ID})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.finished:
	case <-time.After(3 * time.Second):
		t.Fatal("retirement did not finish")
	}
	result, err := host.ManageAgent(transferOperator(t.Context()), AgentRequest{Action: "enforce_retirement", Generation: rotated.RegistrationChange.RetiredGeneration})
	if err != nil || result.HostRetirement.PendingUses != 0 || r.status().State != "closed" || terminal.closed {
		t.Fatal("retirement without verified recovery", result, r.status(), err)
	}
	checkDebugRecord(t, r, false)
}

func TestDebugClientHeartbeatExpiryDetachesAndProbes(t *testing.T) {
	r := simulatedDebugRun(t)
	recordDebugFixture(t, r)
	terminal := r.terminal.(*fakeConnectedSession)
	terminal.emitOutput([]byte("\x1d\x1cfixture:0\x1c\x1d"))
	tokenPattern := regexp.MustCompile(`'([0-9a-f]{12})''([0-9a-f]{12})'`)
	terminal.onWrite = func(q session.WriteRequest) {
		m := tokenPattern.FindSubmatch(q.Data)
		if len(m) == 3 {
			terminal.emitOutput([]byte("\x1e\x1f" + string(m[1]) + string(m[2]) + "\x1f\x1e"))
		}
	}
	if e := r.app.ReleaseLease(WithLocalOperator(t.Context()), terminal.ID(), r.owner); !errors.Is(e, ErrLeaseNotOwned) {
		t.Fatal("managed lease release outside stop:", e)
	}
	r.expires = time.Now().Add(-time.Second)
	go r.monitor()
	select {
	case <-r.finished:
	case <-time.After(3 * time.Second):
		t.Fatal("heartbeat expiry did not recover")
	}
	if s := r.status(); s.State != "closed" {
		t.Fatalf("expiry result: %+v", s)
	}
	if terminal.closed {
		t.Fatal("successful simulated recovery closed Session")
	}
	checkDebugRecord(t, r, false)
}

func TestDebugShellWriteCancellationClosesCapturedStream(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	original := newBlockingWriteSession("original")
	if err := original.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(original); err != nil {
		t.Fatal(err)
	}
	a, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := manager.Reference(original.ID())
	lease, err := a.acquireSessionLease(WithLocalOperator(t.Context()), original, ref, "fixture", LeaseTypeDebug, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &debugRun{app: a, terminal: original, reference: lease.sessionReference, owner: lease.Owner}
	alreadyDone, stop := context.WithCancel(t.Context())
	stop()
	if err := r.writeShellCommand(alreadyDone, "fixture\n"); !errors.Is(err, context.Canceled) || r.touched || original.State() != session.StateOpen {
		t.Fatal("rejected setup touched the terminal", err)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	done := make(chan error, 1)
	go func() { done <- r.writeShellCommand(ctx, "fixture\n") }()
	select {
	case <-original.writeStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("setup write did not reach the stream")
	}
	cancel(ErrClientPermissionDenied)
	select {
	case err := <-done:
		if !errors.Is(err, ErrClientPermissionDenied) || original.State() != session.StateClosed {
			t.Fatal("cancelled write returned before closing its stream", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("revoked write remained blocked")
	}
}

func TestDebugLostOutputClosesSession(t *testing.T) {
	r := simulatedDebugRun(t)
	r.bridgeDone = make(chan struct{})
	r.bridgeErr = debugger.ErrDataLost
	r.bridgeStarted = true
	close(r.bridgeDone)
	go r.monitor()
	select {
	case <-r.finished:
	case <-time.After(time.Second):
		t.Fatal("buffer loss did not terminate debugging")
	}
	if !r.terminal.(*fakeConnectedSession).closed {
		t.Fatal("output loss left Session open")
	}
	if _, e := r.app.WriteSession(WithLocalOperator(context.Background()), r.terminal.ID(), session.WriteRequest{Actor: session.ActorUser, Data: []byte("unsafe")}); e == nil {
		t.Fatal("ordinary writes reopened")
	}
}

type debugFooterTimeout struct{ session.Session }

func (debugFooterTimeout) ReadOutput(context.Context, session.OutputCursor, int) (session.OutputChunk, error) {
	return session.OutputChunk{}, context.DeadlineExceeded
}

func TestDebugStopRetainsRecoveryStageAndCause(t *testing.T) {
	for _, stage := range []string{"detach", "footer", "shell_probe"} {
		t.Run(stage, func(t *testing.T) {
			reply := "^done"
			if stage == "detach" {
				reply = `^error,msg="can't detach process: timeout"`
			}
			r := simulatedDebugRunWithReply(t, reply)
			recordDebugFixture(t, r)
			terminal := r.terminal.(*fakeConnectedSession)
			switch stage {
			case "footer":
				r.protocol.terminal = debugFooterTimeout{terminal}
			case "shell_probe":
				terminal.emitOutput([]byte("\x1d\x1cfixture:0\x1c\x1d"))
				terminal.onWrite = func(session.WriteRequest) { _ = terminal.Close() }
			}
			ctx := WithLocalOperator(t.Context())
			status, err := r.app.StopDebug(ctx, r.id, r.request.Owner, false)
			var failure *DebugRecoveryError
			if !errors.As(err, &failure) || failure.Stage != stage || status.RecoveryFailure != stage || status.State != "failed" {
				t.Fatalf("Stop = %+v, %v", status, err)
			}
			switch stage {
			case "detach":
				var mi *debugger.CommandError
				if !errors.As(err, &mi) || mi.Record.Results["msg"] != "can't detach process: timeout" {
					t.Fatal("lost MI response", err)
				}
			case "footer":
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal("lost footer deadline", err)
				}
			case "shell_probe":
				if !errors.Is(err, session.ErrNotOpen) {
					t.Fatal("lost Session close", err)
				}
			}
			if _, ok := r.app.manager.Reference(terminal.ID()); ok || terminal.State() != session.StateClosed {
				t.Fatal("failed Stop retained the original registration")
			}
			again, retryErr := r.app.StopDebug(ctx, r.id, r.request.Owner, false)
			if again != status || retryErr != err {
				t.Fatal("retry changed the terminal result", again, retryErr)
			}
			checkDebugRecord(t, r, true)
		})
	}
}

func TestDebugMissingFinalACKCannotRestore(t *testing.T) {
	r := simulatedDebugRun(t)
	recordDebugFixture(t, r)
	r.state = "exited"
	r.bridgeDone = make(chan struct{})
	close(r.bridgeDone)
	r.terminal.(*fakeConnectedSession).emitOutput([]byte("\x1d\x1cfixture:0\x1c\x1d"))
	if e := r.stop(nil); e == nil {
		t.Fatal("missing final ACK returned success")
	}
	if s := r.status(); s.State != "failed" {
		t.Fatal(s)
	}
	checkDebugRecord(t, r, true)
}

func TestDebugExpiredHeartbeatCannotBeResurrected(t *testing.T) {
	r := simulatedDebugRun(t)
	r.expires = time.Now().Add(-time.Second)
	r.request.Owner = "client-owner"
	r.commands = map[string]debugCommandResult{}
	if _, e := r.app.DebugCommand(WithLocalOperator(t.Context()), DebugCommandRequest{DebugID: r.id, Owner: r.request.Owner, RequestID: "late-renew", Action: "renew"}); e == nil {
		t.Fatal("late command resurrected heartbeat")
	}
	r.mu.Lock()
	r.appendLocked(debugger.Record{Kind: "lifecycle", Class: "stopped"})
	r.mu.Unlock()
	if _, e := r.app.ReadDebugEvents(WithLocalOperator(t.Context()), r.id, r.request.Owner, 0); e != nil {
		t.Fatal(e)
	}
	if r.status().ExpiresAt.After(time.Now()) {
		t.Fatal("event read resurrected expired heartbeat")
	}
	r.fail("mi", context.DeadlineExceeded)
}
