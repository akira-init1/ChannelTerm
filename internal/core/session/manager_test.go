package session

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestManagerRegisterGetRemove(t *testing.T) {
	manager := NewManager()
	s, err := New("board-1", newFakeTransport())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer s.Close()
	if err := manager.Register(s); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if _, ok := manager.Get("board-1"); !ok {
		t.Error("Get() did not return the registered session")
	}
	if err := manager.Register(s); err != ErrDuplicateSession {
		t.Errorf("duplicate Register() error = %v, want ErrDuplicateSession", err)
	}
	if _, ok := manager.Remove("board-1"); !ok {
		t.Error("Remove() did not return the registered session")
	}
	if _, ok := manager.Get("board-1"); ok {
		t.Error("Get() returned a removed session")
	}
}

func TestManagerPublishesOnlyAcceptedCandidates(t *testing.T) {
	m := NewManager()
	defer m.Close()
	meta := SessionMetadata{Transport: "ssh", Endpoint: "fixture"}
	var published []SessionInfo
	publish := func(info SessionInfo) { published = append(published, info) }
	ctx, cancel := context.WithCancel(t.Context())
	late, _ := New("late", newFakeTransport())
	_, _, err := m.Open(ctx, meta, meta.Endpoint, false, func(context.Context) (Session, error) {
		cancel()
		return late, nil
	}, publish)
	if !errors.Is(err, context.Canceled) || late.State() != StateClosed || len(published) != 0 {
		t.Fatalf("late candidate: %s, published %+v, %v", late.State(), published, err)
	}
	active, _ := New("active", newFakeTransport())
	for i := range 2 {
		info, created, err := m.Open(t.Context(), meta, meta.Endpoint, false, func(context.Context) (Session, error) { return active, nil }, publish)
		if err != nil || created != (i == 0) || len(published) != 1 || published[0] != info {
			t.Fatalf("open %d: %+v, created %v, published %+v, %v", i, info, created, published, err)
		}
	}
}

func TestManagerKeepsOpaqueIDsDisjointFromEveryRegistrationReference(t *testing.T) {
	m := NewManager()
	defer m.Close()
	original, _ := New("board", newFakeTransport())
	if err := m.RegisterWithMetadata(original, SessionMetadata{Transport: "serial"}); err != nil {
		t.Fatal(err)
	}
	ref, _ := m.Reference(original.ID())
	candidate, _ := New(ref, newFakeTransport())
	defer candidate.Close()
	if err := m.Register(candidate); err == nil {
		t.Fatal("new opaque ID shadowed an active reference")
	}
	removed, _ := m.Remove(ref)
	removed.Close()
	meta := SessionMetadata{Transport: "ser"}
	_, _, err := m.Open(t.Context(), meta, "fixture", true, func(context.Context) (Session, error) {
		return candidate, nil
	}, nil)
	if err == nil || candidate.State() != StateClosed {
		t.Fatal("opening with a retired reference should reject and close the candidate", err)
	}
	successor, _ := New("replacement", newFakeTransport())
	if err := m.RegisterWithMetadata(successor, meta); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Get(ref); ok {
		t.Fatal("transport prefix alias reused the retired reference")
	}
}

func TestManagerConcurrentResourceBindingHasOneWinner(t *testing.T) {
	m := NewManager()
	defer m.Close()
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, id := range []string{"first", "second"} {
		s, err := New(id, newFakeTransport())
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Register(s); err != nil {
			t.Fatal(err)
		}
		ref, _ := m.Reference(id)
		generation, _ := m.RegistrationIdentity(id, ref)
		go func() {
			<-start
			results <- m.BindResource(id, generation, "resource", nil)
		}()
	}
	close(start)
	var accepted, rejected int
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, ErrResourceBindingConflict):
			rejected++
		default:
			t.Fatal(err)
		}
	}
	if accepted != 1 || rejected != 1 || m.ActiveResourceBindings()["resource"] == "" {
		t.Fatalf("accepted %d, rejected %d", accepted, rejected)
	}
}

func TestManagerListReturnsSessionSnapshot(t *testing.T) {
	manager := NewManager()
	defer manager.Close()
	first, err := New("board-1", newFakeTransport())
	if err != nil {
		t.Fatalf("New() first error = %v", err)
	}
	second, err := New("board-2", newFakeTransport())
	if err != nil {
		t.Fatalf("New() second error = %v", err)
	}
	if err := manager.Register(first); err != nil {
		t.Fatalf("Register() first error = %v", err)
	}
	if err := manager.Register(second); err != nil {
		t.Fatalf("Register() second error = %v", err)
	}

	listed := manager.List()
	if len(listed) != 2 {
		t.Fatalf("List() returned %d sessions, want 2", len(listed))
	}
	if removed, ok := manager.Remove("board-1"); ok {
		defer removed.Close()
	} else {
		t.Fatal("Remove() did not return the registered session")
	}
	if len(listed) != 2 {
		t.Errorf("List() snapshot length = %d after Remove(), want 2", len(listed))
	}
}

func TestManagerListInfoReturnsFixedMetadata(t *testing.T) {
	manager := NewManager()
	defer manager.Close()
	terminal, err := New("board-1", newFakeTransport())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	metadata := SessionMetadata{Transport: "serial", Endpoint: "COM8", Label: "imx6ull-left"}
	if err := manager.RegisterWithMetadata(terminal, metadata); err != nil {
		t.Fatalf("RegisterWithMetadata() error = %v", err)
	}

	infos := manager.ListInfo()
	if len(infos) != 1 {
		t.Fatalf("ListInfo() returned %d entries, want 1", len(infos))
	}
	metadata.Reference = "SER-1"
	if got := infos[0]; got.ID != "board-1" || got.Metadata != metadata || got.State != StateOpen {
		t.Errorf("ListInfo() = %+v, want ID, metadata, and open state", got)
	}

	if err := manager.RegisterWithMetadata(terminal, SessionMetadata{Label: "duplicate"}); err != ErrDuplicateSession {
		t.Errorf("duplicate RegisterWithMetadata() error = %v, want ErrDuplicateSession", err)
	}
}

func TestManagerReferencesUseTransportPrefixesAndAreNotReused(t *testing.T) {
	manager := NewManager()
	defer manager.Close()
	for _, entry := range []struct {
		id        string
		transport string
		wantRef   string
	}{
		{id: "serial-one", transport: "serial", wantRef: "SER-1"},
		{id: "ssh-one", transport: "ssh", wantRef: "SSH-1"},
		{id: "telnet-one", transport: "telnet", wantRef: "TELNET-1"},
	} {
		terminal, err := New(entry.id, newFakeTransport())
		if err != nil {
			t.Fatalf("New(%q) error = %v", entry.id, err)
		}
		if err := manager.RegisterWithMetadata(terminal, SessionMetadata{Transport: entry.transport}); err != nil {
			t.Fatalf("RegisterWithMetadata(%q) error = %v", entry.id, err)
		}
		if got, ok := manager.Reference(entry.id); !ok || got != entry.wantRef {
			t.Errorf("Reference(%q) = %q, %t; want %q, true", entry.id, got, ok, entry.wantRef)
		}
		if got, ok := manager.Get(entry.wantRef); !ok || got.ID() != entry.id {
			t.Errorf("Get(%q) = %v, %t; want %q, true", entry.wantRef, got, ok, entry.id)
		}
	}
	if removed, ok := manager.Remove("SER-1"); ok {
		defer removed.Close()
	} else {
		t.Fatal("Remove(SER-1) did not resolve the short reference")
	}
	terminal, err := New("serial-two", newFakeTransport())
	if err != nil {
		t.Fatalf("New(serial-two) error = %v", err)
	}
	if err := manager.RegisterWithMetadata(terminal, SessionMetadata{Transport: "serial"}); err != nil {
		t.Fatalf("RegisterWithMetadata(serial-two) error = %v", err)
	}
	if got, ok := manager.Reference("serial-two"); !ok || got != "SER-2" {
		t.Errorf("Reference(serial-two) = %q, %t; want SER-2, true", got, ok)
	}
}

func TestManagerCloseClosesRegisteredSessions(t *testing.T) {
	manager := NewManager()
	terminal := newFakeTransport()
	s, err := New("board-1", terminal)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := manager.Register(s); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := manager.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if terminal.closeCount() != 1 {
		t.Errorf("transport close calls = %d, want 1", terminal.closeCount())
	}
	if _, ok := manager.Get("board-1"); ok {
		t.Error("Get() returned a session after manager Close()")
	}
}

type heldCloseSession struct {
	Session
	started chan struct{}
	release chan struct{}
	err     error
}

func (s *heldCloseSession) Close() error {
	close(s.started)
	<-s.release
	return errors.Join(s.err, s.Session.Close())
}

func TestManagerCloseSharesCompletionAndError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := NewManager()
		base, err := New("board", newFakeTransport())
		if err != nil {
			t.Fatal(err)
		}
		terminal := &heldCloseSession{
			Session: base, started: make(chan struct{}), release: make(chan struct{}),
			err: errors.New("device cleanup failed"),
		}
		if err := manager.Register(terminal); err != nil {
			t.Fatal(err)
		}
		first, second := make(chan error, 1), make(chan error, 1)
		go func() { first <- manager.Close() }()
		<-terminal.started
		go func() { second <- manager.Close() }()
		synctest.Wait()
		if len(second) != 0 {
			t.Error("second Close returned before device cleanup finished")
		}
		close(terminal.release)
		for _, err := range []error{<-first, <-second, manager.Close()} {
			if !errors.Is(err, terminal.err) {
				t.Errorf("Close() = %v, want device cleanup error", err)
			}
		}
	})
}

func TestManagerShutdownJoinsRegistrationCleanup(t *testing.T) {
	for _, cause := range []string{"channel read failure", "operator disconnect"} {
		t.Run(cause, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				reporting, reported := make(chan struct{}), make(chan struct{})
				manager := NewObservedManager(func(event, ref, reason string) {
					if event == "session_close_error" {
						close(reporting)
						<-reported
					}
				})
				transport := newBlockedWriteTransport()
				s, err := New("board", transport)
				if err != nil {
					t.Fatal(err)
				}
				if err := manager.Register(s); err != nil {
					t.Fatal(err)
				}
				started, release := make(chan struct{}), make(chan struct{})
				cleanupErr := errors.New("execution claim release failed")
				info := manager.ListInfo()[0]
				if err := manager.BindResource(s.ID(), info.Generation, "fixture", func() error {
					close(started)
					<-release
					return cleanupErr
				}); err != nil {
					t.Fatal(err)
				}
				if cause == "channel read failure" {
					transport.Close()
				} else {
					removed, ok := manager.TakeRegistrationForClose(s.ID(), info.Metadata.Reference)
					if !ok {
						t.Fatal("original registration missing")
					}
					go manager.CloseRemoved(removed, info.Metadata.Reference, "operator_release")
				}
				<-started
				done := make(chan error, 1)
				go func() { done <- manager.Close() }()
				synctest.Wait()
				select {
				case err := <-done:
					close(release)
					t.Fatalf("shutdown returned during registration cleanup: %v", err)
				default:
				}
				close(release)
				<-reporting
				synctest.Wait()
				if len(done) != 0 {
					t.Error("shutdown returned before the close error observer finished")
				}
				close(reported)
				for _, err := range []error{<-done, manager.Close()} {
					if !errors.Is(err, cleanupErr) {
						t.Fatalf("shutdown lost registration cleanup error: %v", err)
					}
				}
			})
		})
	}
}

func TestRegistrationCloseIncludesFinalizerFailure(t *testing.T) {
	events := make(chan string, 2)
	m := NewObservedManager(func(event, ref, reason string) { events <- event })
	finalErr := errors.New("fixture finalizer failure")
	if err := m.BindRegistrationFinalizer(func(id, ref string) error { return finalErr }); err != nil {
		t.Fatal(err)
	}
	stream, err := New("board", newFakeTransport())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Register(stream); err != nil {
		t.Fatal(err)
	}
	ref, _ := m.Reference("board")
	observed := m.ObserveRegistrationClose("board", ref)
	if err := m.Close(); !errors.Is(err, finalErr) {
		t.Fatalf("shutdown: %v", err)
	}
	if err := observed.Wait(); !errors.Is(err, finalErr) {
		t.Fatalf("original receipt: %v", err)
	}
	if <-events != "session_created" || <-events != "session_close_error" {
		t.Fatal("incorrect lifecycle evidence")
	}
}

func TestRegistrationFinalizerHasOneRuntimeOwner(t *testing.T) {
	manager := NewManager()
	if err := manager.BindRegistrationFinalizer(nil); err == nil {
		t.Fatal("accepted a missing finalizer")
	}
	finalize := func(string, string) error { return nil }
	if err := manager.BindRegistrationFinalizer(finalize); err != nil {
		t.Fatal(err)
	}
	if err := manager.BindRegistrationFinalizer(finalize); err == nil {
		t.Fatal("replaced the runtime finalizer")
	}
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	if err := manager.BindRegistrationFinalizer(finalize); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("binding after shutdown returned %v", err)
	}
}

func TestManagerReapsSessionAfterReadFailure(t *testing.T) {
	for _, test := range []struct {
		name    string
		readErr error
	}{
		{name: "device error", readErr: errors.New("device disconnected")},
		{name: "end of stream", readErr: io.EOF},
	} {
		t.Run(test.name, func(t *testing.T) {
			notifications := make(chan [3]string, 2)
			manager := NewObservedManager(func(event, ref, reason string) { notifications <- [3]string{event, ref, reason} })
			terminal := &failingTransport{readErr: test.readErr}
			core, err := New("board-1", terminal, WithReceiveBufferCapacity(64))
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			if err := manager.Register(core); err != nil {
				t.Fatalf("Register() error = %v", err)
			}

			for _, expected := range [][3]string{{"session_created", "SESSION-1", ""}, {"session_closed", "SESSION-1", "channel_read_failed"}} {
				select {
				case got := <-notifications:
					if got != expected {
						t.Fatalf("got %+v want %+v", got, expected)
					}
				case <-time.After(time.Second):
					t.Fatal("missing lifecycle event")
				}
			}
			deadline := time.Now().Add(time.Second)
			for {
				_, registered := manager.Get(core.ID())
				core.receive.mu.Lock()
				receiveReleased := core.receive.data == nil
				core.receive.mu.Unlock()
				if !registered && terminal.closeCount() == 1 && receiveReleased {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("failed Session cleanup: registered=%t close calls=%d receive released=%t", registered, terminal.closeCount(), receiveReleased)
				}
				time.Sleep(time.Millisecond)
			}

			if got := core.State(); got != StateClosed {
				t.Errorf("State() = %s, want %s", got, StateClosed)
			}
			core.activity.mu.Lock()
			activityReleased := core.activity.events == nil
			core.activity.mu.Unlock()
			if !activityReleased {
				t.Error("activity buffer retained storage after failed Session cleanup")
			}
			core.events.mu.Lock()
			eventsReleased := core.events.events == nil
			core.events.mu.Unlock()
			if !eventsReleased {
				t.Error("event buffer retained storage after failed Session cleanup")
			}
		})
	}
}

func TestManagerIgnoresRemovedSessionLifecycleAfterIDReuse(t *testing.T) {
	manager := NewManager()
	failRead := make(chan struct{})
	first, err := New("board-1", &failingTransport{readErr: errors.New("device disconnected"), readReady: failRead})
	if err != nil {
		t.Fatalf("New() first error = %v", err)
	}
	if err := manager.Register(first); err != nil {
		t.Fatalf("Register() first error = %v", err)
	}
	if removed, ok := manager.Remove(first.ID()); !ok || removed != first {
		t.Fatalf("Remove() = %v, %t; want first Session, true", removed, ok)
	}

	second, err := New("board-1", newFakeTransport())
	if err != nil {
		t.Fatalf("New() second error = %v", err)
	}
	if err := manager.Register(second); err != nil {
		t.Fatalf("Register() second error = %v", err)
	}
	close(failRead)

	select {
	case <-first.readerDone:
	case <-time.After(time.Second):
		t.Fatal("first Session reader did not report failure")
	}
	if got, ok := manager.Get(second.ID()); !ok || got != second {
		t.Errorf("Get() = %v, %t; want second Session, true", got, ok)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close() first error = %v", err)
	}
	if err := manager.Close(); err != nil {
		t.Fatalf("Manager.Close() error = %v", err)
	}
}

func TestManagerOpenSharesOneEndpointSession(t *testing.T) {
	manager := NewManager()
	defer manager.Close()
	metadata := SessionMetadata{Transport: "serial", Endpoint: "COM8"}
	var createdCount int
	var createdMu sync.Mutex
	results := make(chan struct {
		info    SessionInfo
		created bool
		err     error
	}, 2)
	for range 2 {
		go func() {
			info, created, err := manager.Open(context.Background(), metadata, metadata.Endpoint, false, func(context.Context) (Session, error) {
				createdMu.Lock()
				createdCount++
				createdMu.Unlock()
				return New("shared-board", newFakeTransport())
			}, nil)
			results <- struct {
				info    SessionInfo
				created bool
				err     error
			}{info: info, created: created, err: err}
		}()
	}
	first := <-results
	second := <-results
	if first.err != nil || second.err != nil {
		t.Fatalf("Open() errors = %v, %v", first.err, second.err)
	}
	createdMu.Lock()
	count := createdCount
	createdMu.Unlock()
	if count != 1 {
		t.Errorf("create calls = %d, want 1", count)
	}
	if first.info.ID != "shared-board" || second.info.ID != "shared-board" {
		t.Errorf("session IDs = %q, %q, want shared-board", first.info.ID, second.info.ID)
	}
	if first.created == second.created {
		t.Errorf("created results = %t, %t, want exactly one creator", first.created, second.created)
	}
}

func TestManagerCloseWaitsForOpeningAndRejectsRegistration(t *testing.T) {
	manager := NewManager()
	createStarted := make(chan struct{})
	allowCreate := make(chan struct{})
	created := make(chan Session, 1)
	result := make(chan error, 1)
	go func() {
		_, _, err := manager.Open(context.Background(), SessionMetadata{Transport: "serial", Endpoint: "COM8"}, "COM8", false, func(context.Context) (Session, error) {
			close(createStarted)
			<-allowCreate
			terminal, createErr := New("opening", newFakeTransport())
			created <- terminal
			return terminal, createErr
		}, nil)
		result <- err
	}()
	<-createStarted

	closed := make(chan error, 1)
	go func() { closed <- manager.Close() }()
	select {
	case err := <-closed:
		t.Fatalf("Close() returned before opening finished: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(allowCreate)
	if err := <-result; !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("Open() error = %v, want ErrManagerClosed", err)
	}
	if err := <-closed; err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	terminal := <-created
	if terminal.State() != StateClosed {
		t.Errorf("opening candidate state = %q, want closed", terminal.State())
	}
	if got := manager.List(); len(got) != 0 {
		t.Errorf("List() after Close = %v, want empty", got)
	}

	late, err := New("late", newFakeTransport())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = late.Close() }()
	if err := manager.Register(late); !errors.Is(err, ErrManagerClosed) {
		t.Errorf("Register() after Close error = %v, want ErrManagerClosed", err)
	}
}
