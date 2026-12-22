package session

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

func TestManagerRegisterGetRemove(t *testing.T) {
	manager := NewManager()
	s, err := New("board-1", newFakeTransport())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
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

func TestManagerListReturnsSessionSnapshot(t *testing.T) {
	manager := NewManager()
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
	if _, ok := manager.Remove("board-1"); !ok {
		t.Fatal("Remove() did not return the registered session")
	}
	if len(listed) != 2 {
		t.Errorf("List() snapshot length = %d after Remove(), want 2", len(listed))
	}
}

func TestManagerListInfoReturnsFixedMetadata(t *testing.T) {
	manager := NewManager()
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
	if got := infos[0]; got.ID != "board-1" || got.Metadata != metadata || got.State != StateNew {
		t.Errorf("ListInfo() = %+v, want ID, metadata, and new state", got)
	}

	if err := manager.RegisterWithMetadata(terminal, SessionMetadata{Label: "duplicate"}); err != ErrDuplicateSession {
		t.Errorf("duplicate RegisterWithMetadata() error = %v, want ErrDuplicateSession", err)
	}
}

func TestManagerSetLabelKeepsIdentityAndChecksShutdownReview(t *testing.T) {
	manager := NewManager()
	defer manager.Close()
	terminal, err := New("id", newFakeTransport())
	if err != nil {
		t.Fatal(err)
	}
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, SessionMetadata{Transport: "serial", Endpoint: "COM4"}); err != nil {
		t.Fatal(err)
	}
	previous := manager.ListInfo()[0]
	if manager.SetLabel(previous.Metadata.Reference, previous.Metadata.Reference, "wrong") || manager.SetLabel(previous.ID, "SER-2", "wrong") {
		t.Fatal("accepted stale identity")
	}
	if !manager.SetLabel(previous.ID, previous.Metadata.Reference, "lab") {
		t.Fatal("rename failed")
	}
	if manager.BeginShutdown(map[string]SessionMetadata{previous.ID: previous.Metadata}) {
		t.Fatal("accepted stale shutdown review")
	}
	current := manager.ListInfo()[0]
	previous.Metadata.Label = "lab"
	if current != previous {
		t.Fatalf("changed identity: %+v", current)
	}
	if !manager.BeginShutdown(map[string]SessionMetadata{current.ID: current.Metadata}) || manager.SetLabel(current.ID, current.Metadata.Reference, "late") {
		t.Fatal("rename crossed shutdown")
	}
}

func TestManagerReferencesUseTransportPrefixesAndAreNotReused(t *testing.T) {
	manager := NewManager()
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
	if _, ok := manager.Remove("SER-1"); !ok {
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
	if err := s.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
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

func TestManagerReapsSessionAfterReadFailure(t *testing.T) {
	for _, test := range []struct {
		name    string
		readErr error
	}{
		{name: "device error", readErr: errors.New("device disconnected")},
		{name: "end of stream", readErr: io.EOF},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager := NewManager()
			terminal := &failingTransport{readErr: test.readErr}
			core, err := New("board-1", terminal, WithReceiveBufferCapacity(64))
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			if err := core.Connect(context.Background()); err != nil {
				t.Fatalf("Connect() error = %v", err)
			}
			if err := manager.Register(core); err != nil {
				t.Fatalf("Register() error = %v", err)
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
	if err := first.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() first error = %v", err)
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

func TestManagerGetOrCreateSharesOneEndpointSession(t *testing.T) {
	manager := NewManager()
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
			info, created, err := manager.GetOrCreate(context.Background(), metadata, func() (Session, error) {
				createdMu.Lock()
				createdCount++
				createdMu.Unlock()
				return New("shared-board", newFakeTransport())
			})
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
		t.Fatalf("GetOrCreate() errors = %v, %v", first.err, second.err)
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
		_, _, err := manager.GetOrCreate(context.Background(), SessionMetadata{Transport: "serial", Endpoint: "COM8"}, func() (Session, error) {
			close(createStarted)
			<-allowCreate
			terminal, createErr := New("opening", newFakeTransport())
			created <- terminal
			return terminal, createErr
		})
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
		t.Fatalf("GetOrCreate() error = %v, want ErrManagerClosed", err)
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

func TestShutdownRejectsChangedSnapshot(t *testing.T) {
	m := NewManager()
	defer m.Close()
	terminal, err := New("id", newFakeTransport())
	if err != nil {
		t.Fatal(err)
	}
	if err = m.RegisterWithMetadata(terminal, SessionMetadata{Transport: "serial", Endpoint: "COM8"}); err != nil {
		t.Fatal(err)
	}
	info := m.ListInfo()[0]
	if m.BeginShutdown(nil) || m.BeginShutdown(map[string]SessionMetadata{"id": {Endpoint: "COM9"}}) {
		t.Fatal("accepted changed membership")
	}
	if !m.BeginShutdown(map[string]SessionMetadata{info.ID: info.Metadata}) {
		t.Fatal("rejected exact set")
	}
	if m.BeginShutdown(map[string]SessionMetadata{info.ID: info.Metadata}) {
		t.Fatal("accepted duplicate stop")
	}
	next, err := New("other", newFakeTransport())
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if err = m.Register(next); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("late session: %v", err)
	}
}
