package app

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/channel"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestQueuedRawWriterCannotUseRepublishedGrant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, _, _ := instanceFixture(t)
		agent := controlTestClient(t, a, fixtureWriterID, "agent")
		ref, _ := a.manager.Reference("board")
		generation, _ := a.manager.RegistrationIdentity("board", ref)
		set := func(operation, tag string) {
			t.Helper()
			if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), "board", generation, operation, fixtureWriterID, tag); err != nil {
				t.Fatal(err)
			}
			if operation == "write" && tag != "" {
				approveFixtureEffect(t, a, agent, "board", operation)
			}
		}
		tag := credentialGeneration(agent)
		set("read", tag)
		idle, err := a.SessionControl(agent, ref)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.BeginControl(agent, ref, controlProof(idle)); !errors.Is(err, ErrClientPermissionDenied) {
			t.Fatal("read-only grant reserved control", err)
		}
		set("write", tag)
		active, err := a.BeginControl(agent, ref, controlProof(idle))
		if err != nil {
			t.Fatal(err)
		}
		ctx := WithControlProof(agent, controlProof(active))
		write := func() error {
			_, err := a.WriteSession(ctx, ref, session.WriteRequest{Actor: session.ActorAgent, Data: []byte("fixture")})
			return err
		}
		gate, releaseGate := a.leases.borrowGate("board")
		defer releaseGate()
		gate.Lock()
		writes := make(chan error, 1)
		leases := make(chan error, 1)
		go func() { writes <- write() }()
		go func() { _, err := a.AcquireLease(ctx, ref, "queued", LeaseTypeTerminal); leases <- err }()
		synctest.Wait()
		set("write", "")
		set("write", tag)
		// Both old admissions must exit while an unrelated holder still has
		// the gate. Republishing the same tag cannot authorize either one.
		synctest.Wait()
		completedWhileLocked := len(writes) == 1 && len(leases) == 1
		gate.Unlock()
		if !completedWhileLocked {
			t.Fatal("revoked admission still waiting for the gate")
		}
		for _, ch := range []chan error{writes, leases} {
			if err := <-ch; !errors.Is(err, ErrClientPermissionDenied) {
				t.Fatal("stale admission", err)
			}
		}
		idle, err = a.SessionControl(agent, ref)
		if err != nil || idle.State != "idle" {
			t.Fatal("unused scope survived withdrawal", idle, err)
		}
		active, err = a.BeginControl(agent, ref, controlProof(idle))
		if err != nil {
			t.Fatal(err)
		}
		ctx = WithControlProof(agent, controlProof(active))
		if err := write(); err != nil {
			t.Fatal("new admission", err)
		}
	})
}

func TestWriterWithdrawalRetiresOnlyItsOriginalLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, _, _ := instanceFixture(t)
		writer := controlTestWriter(t, a, "board")
		grantFixtureWriter(t, a, writer, "other")
		acquire := func(target string) SessionLease {
			t.Helper()
			idle, err := a.SessionControlProof(writer, target)
			if err != nil {
				t.Fatal(err)
			}
			lease, err := a.AcquireLease(WithControlProof(writer, idle), target, "same-token", LeaseTypeTerminal)
			if err != nil {
				t.Fatal(err)
			}
			return lease
		}
		original := acquire("board")
		other := acquire("other")
		generation, _ := a.manager.RegistrationIdentity("board", original.sessionReference)
		if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), "board", generation, "write", fixtureWriterID, ""); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if _, active, err := a.LeaseStatus("board"); active || err != nil {
			t.Fatal("untouched original did not retire cleanly", active, err)
		}
		if _, err := a.RenewLease(WithControlProof(writer, other.Control), "other", other.Owner); err != nil {
			t.Fatal("unrelated grant withdrawn", err)
		}
		grantFixtureWriter(t, a, writer, "board")
		next := acquire("board")
		a.leases.revokeClientLease(&original)
		if _, err := a.RenewLease(WithControlProof(writer, next.Control), "board", next.Owner); err != nil {
			t.Fatal("old cancellation retired new lease", err)
		}
	})
}

// Accept a prefix and publish withdrawal before the Session can submit the rest.
type withdrawingChannel struct {
	channel.Channel
	accepted []byte
	withdraw func()
}

func (c *withdrawingChannel) Write(p []byte) (int, error) {
	if len(c.accepted) == 0 {
		c.accepted = append(c.accepted, p[0])
		c.withdraw()
		return 1, nil
	}
	c.accepted = append(c.accepted, p...)
	return len(p), nil
}

func TestWriterWithdrawalStopsPhysicalShortWrite(t *testing.T) {
	for _, mode := range []string{"resource withdrawal", "human takeover"} {
		t.Run(mode, func(t *testing.T) { checkPhysicalShortWrite(t, mode) })
	}
}

func checkPhysicalShortWrite(t *testing.T, mode string) {
	t.Helper()
	a, _, _ := instanceFixture(t)
	local, peer := net.Pipe()
	defer peer.Close()
	stream, err := channel.NewStream(local)
	if err != nil {
		t.Fatal(err)
	}
	physical := &withdrawingChannel{Channel: stream}
	terminal, err := session.New("short", physical)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.manager.Register(terminal); err != nil {
		t.Fatal(err)
	}
	writer := controlTestWriter(t, a, terminal.ID())
	ref, _ := a.manager.Reference(terminal.ID())
	generation, _ := a.manager.RegistrationIdentity(terminal.ID(), ref)
	physical.withdraw = func() {
		if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), terminal.ID(), generation, "write", fixtureWriterID, ""); err != nil {
			t.Fatal(err)
		}
	}
	idle, err := a.SessionControlProof(writer, ref)
	if err != nil {
		t.Fatal(err)
	}
	active, err := a.BeginOperationControl(writer, ref, idle)
	if err != nil {
		t.Fatal(err)
	}
	want := ErrClientPermissionDenied
	if mode == "human takeover" {
		want = ErrControlStale
		human := controlTestClient(t, a, "operator", "user")
		physical.withdraw = func() {
			// Hold the cleanup callback to observe the instant that takeover
			// becomes authoritative, before any asynchronous physical close.
			result, cleanup, err := a.fenceTakeover(human, terminal, ref, controlProof(active))
			if err != nil || result.Status != "stopping" || cleanup == nil {
				t.Fatal("takeover", result, err)
			}
			t.Cleanup(cleanup)
		}
	}
	n, err := a.WriteSession(WithControlProof(writer, controlProof(active)), ref, session.WriteRequest{Actor: session.ActorAgent, Data: []byte("abc")})
	if !errors.Is(err, want) || n != 1 || string(physical.accepted) != "a" {
		t.Fatalf("accepted %q, reported %d bytes, error %v", physical.accepted, n, err)
	}
}

func TestWriterWithdrawalInterruptsBlockedSingleWrite(t *testing.T) {
	a, _, _ := instanceFixture(t)
	terminal := newBlockingWriteSession("blocked")
	if err := a.manager.Register(terminal); err != nil {
		t.Fatal(err)
	}
	writer := controlTestWriter(t, a, terminal.ID())
	ref, _ := a.manager.Reference(terminal.ID())
	generation, _ := a.manager.RegistrationIdentity(terminal.ID(), ref)
	idle, err := a.SessionControlProof(writer, ref)
	if err != nil {
		t.Fatal(err)
	}
	active, err := a.BeginOperationControl(writer, ref, idle)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := a.WriteSession(WithControlProof(writer, controlProof(active)), ref, session.WriteRequest{Actor: session.ActorAgent, Data: []byte("fixture")})
		done <- err
	}()
	select {
	case <-terminal.writeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("write did not reach original transport")
	}
	if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), terminal.ID(), generation, "write", fixtureWriterID, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrClientPermissionDenied) || !errors.Is(err, session.ErrNotOpen) {
			t.Fatal("lost withdrawal or transport error", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("revoked scope left its transport write blocked")
	}
}

func TestCommandGrantWithdrawalAllowsVerifiedCleanup(t *testing.T) {
	a, _, _ := instanceFixture(t)
	ctx := controlTestCommandAgent(t, a)
	target, _ := a.manager.Get("board")
	board := target.(*fakeConnectedSession)
	ref, _ := a.manager.Reference(board.ID())
	generation, _ := a.manager.RegistrationIdentity(board.ID(), ref)
	started := make(chan struct{})
	var token string
	board.onWrite = func(q session.WriteRequest) {
		if len(q.Data) == 1 && q.Data[0] == 3 {
			board.emitOutput([]byte("\x1d\x1c" + token + ":130\x1c\x1d"))
			return
		}
		board.mu.Lock()
		event := board.events[len(board.events)-1]
		token = strings.TrimPrefix(event.Metadata["command_id"].(string), "CMD-")
		board.mu.Unlock()
		board.emitOutput([]byte("\x1e\x1f" + token + "\x1f\x1e"))
		close(started)
	}
	idle, err := a.SessionControlProof(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.BeginControl(ctx, ref, idle); !errors.Is(err, ErrTerminalWriteGrantRequired) {
		t.Fatal("command grant allowed raw control", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := a.ExecuteTerminalCommand(WithControlProof(ctx, idle), ref, "pwd")
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("command did not start")
	}
	if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), board.ID(), generation, "exec", fixtureWriterID, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrTerminalExecGrantRequired) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("command did not stop")
	}
	if board.State() != session.StateOpen || !strings.HasSuffix(string(board.writtenData()), string([]byte{3})) {
		t.Fatal("verified cleanup did not return the stream")
	}
}

func TestManagedGrantWithdrawalReleasesBlockedWrite(t *testing.T) {
	for _, boot := range []bool{false, true} {
		name := "command"
		if boot {
			name = "boot"
		}
		t.Run(name, func(t *testing.T) { checkBlockedTaskWithdrawal(t, boot) })
	}
}

func checkBlockedTaskWithdrawal(t *testing.T, boot bool) {
	synctest.Test(t, func(t *testing.T) {
		a, _, _ := instanceFixture(t)
		board := newBlockingWriteSession("command-board")
		if err := a.manager.RegisterWithMetadata(board, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
			t.Fatal(err)
		}
		writer := controlTestWriter(t, a, board.ID())
		ref, _ := a.manager.Reference(board.ID())
		generation, _ := a.manager.RegistrationIdentity(board.ID(), ref)
		idle, err := a.SessionControlProof(writer, ref)
		if err != nil {
			t.Fatal(err)
		}
		ctx := WithControlProof(writer, idle)
		if _, err := a.ExecuteTerminalCommand(ctx, ref, "pwd"); !errors.Is(err, ErrTerminalExecGrantRequired) {
			t.Fatal("raw write granted command access", err)
		}
		set := func(tag string) {
			t.Helper()
			if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), board.ID(), generation, "exec", fixtureWriterID, tag); err != nil {
				t.Fatal(err)
			}
		}
		set(credentialGeneration(writer))
		approveFixtureEffect(t, a, writer, board.ID(), "exec")
		if boot {
			if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), board.ID(), generation, "uboot", fixtureWriterID, credentialGeneration(writer)); err != nil {
				t.Fatal(err)
			}
		}
		done := make(chan error, 1)
		go func() {
			if boot {
				request := bootTestRequest()
				request.Mode, request.RebootCommand = "reboot", "fixture"
				_, err := a.EnterUBoot(ctx, ref, request)
				done <- err
				return
			}
			_, err := a.ExecuteTerminalCommand(ctx, ref, "pwd")
			done <- err
		}()
		select {
		case <-board.writeStarted:
		case err := <-done:
			t.Fatal("command was not admitted", err)
		}
		set("")
		set(credentialGeneration(writer))
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("blocking transport returned before cleanup")
		default:
		}
		time.Sleep(terminalCommandRecoveryTimeout + time.Millisecond)
		if err := <-done; !errors.Is(err, ErrTerminalExecGrantRequired) || !errors.Is(err, session.ErrNotOpen) {
			t.Fatal("lost revocation or physical failure", err)
		}
		if _, ok := a.manager.Get("board"); !ok {
			t.Fatal("isolated another registration")
		}
	})
}

func TestRevokingRequiredBootPermissionCancelsOriginalTask(t *testing.T) {
	for _, effect := range []terminalEffect{bootEntry, managedTerminalCommand, terminalObservation} {
		t.Run(string(effect), func(t *testing.T) {
			a, board := newSerialTestApplication(t)
			ctx := controlTestClient(t, a, fixtureWriterID, "agent")
			ref, _ := a.manager.Reference(board.ID())
			generation, _ := a.manager.RegistrationIdentity(board.ID(), ref)
			set := func(operation terminalEffect, issuance string) {
				t.Helper()
				if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), board.ID(), generation, string(operation), fixtureWriterID, issuance); err != nil {
					t.Fatal(err)
				}
			}
			request := bootTestRequest()
			tag := credentialGeneration(ctx)
			set(bootEntry, tag)
			switch effect {
			case managedTerminalCommand:
				set(effect, tag)
				request.Mode, request.RebootCommand = "reboot", "fixture"
			case terminalObservation:
				set(effect, tag)
				request.Capture = true
			}
			idle, err := a.SessionControlProof(ctx, ref)
			if err != nil {
				t.Fatal(err)
			}
			var result UBootResult
			done := make(chan error, 1)
			go func() {
				var runErr error
				result, runErr = a.EnterUBoot(WithControlProof(ctx, idle), ref, request)
				done <- runErr
			}()
			waitBootReady(t, board)
			set(effect, "")
			set(effect, tag)
			select {
			case err := <-done:
				if !errors.Is(err, effect.denied()) || result.DiagnosticID != "" || board.State() != session.StateOpen {
					t.Fatal("withdrawn boot task", result, err, board.State())
				}
			case <-time.After(3 * time.Second):
				t.Fatal("revocation did not cancel the original task")
			}
		})
	}
}

type withdrawingBootCapture struct {
	*fakeConnectedSession
	withdraw func()
}

func (s *withdrawingBootCapture) ReadRecentActivity(limit int) (session.ActivityChunk, error) {
	chunk, err := s.fakeConnectedSession.ReadRecentActivity(limit)
	s.withdraw()
	return chunk, err
}

func TestBootCaptureWithdrawalDuringEncodingPreventsPublication(t *testing.T) {
	a, board := newSerialTestApplication(t)
	ctx := controlTestClient(t, a, fixtureWriterID, "agent")
	ref, _ := a.manager.Reference(board.ID())
	generation, _ := a.manager.RegistrationIdentity(board.ID(), ref)
	set := func(op, tag string) {
		t.Helper()
		if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), board.ID(), generation, op, fixtureWriterID, tag); err != nil {
			t.Fatal(err)
		}
	}
	tag := credentialGeneration(ctx)
	set("uboot", tag)
	set("read", tag)
	work, finish, err := a.guardTerminalTask(ctx, board.ID(), ref, "fixture-owner", bootEntry, terminalObservation)
	if err != nil {
		t.Fatal(err)
	}
	defer finish(&err)
	stream := &withdrawingBootCapture{board, func() {
		set("read", "")
		set("read", tag)
	}}
	archive, err := a.exportBootDiagnostics(context.WithoutCancel(work), stream, operationSource{}, &diagnosticCapture{}, UBootResult{})
	if !errors.Is(err, ErrClientPermissionDenied) || archive.ID != "" || len(a.diagnostics.entries) != 0 {
		t.Fatal("old capture published after regrant", archive, err)
	}
}

func TestSavedChannelWriteRequiresPublicationForVerifiedTarget(t *testing.T) {
	a, _, _ := instanceFixture(t)
	root := t.TempDir()
	a.catalog = config.ChannelCatalog{Path: filepath.Join(root, "channels.json")}
	a.configPath = filepath.Join(root, "config.toml")
	s := newFakeConnectedSession("saved-stream")
	if err := a.manager.RegisterWithMetadata(s, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
		t.Fatal(err)
	}
	human := transferOperator(t.Context())
	saved, err := a.catalog.Create(human, "workbench", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := a.manager.Reference(s.ID())
	generation, _ := a.manager.RegistrationIdentity(s.ID(), ref)
	writer := controlTestWriter(t, a, s.ID())
	if err := a.BindSavedChannel(human, saved.ID, s.ID(), generation); err != nil {
		t.Fatal(err)
	}
	tag := credentialGeneration(writer)
	rule := config.TerminalAccessRule{ChannelTarget: config.ChannelTarget{Endpoint: saved.Endpoint}, Write: map[string]string{fixtureWriterID: tag}}
	save := func(rule config.TerminalAccessRule) {
		t.Helper()
		if err := config.Save(a.configPath, config.File{TerminalAccess: map[string]config.TerminalAccessRule{saved.ID: rule}}); err != nil {
			t.Fatal(err)
		}
	}
	save(rule)
	idle, err := a.SessionControl(human, ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.BeginControl(writer, ref, controlProof(idle)); !errors.Is(err, ErrTerminalWriteGrantRequired) {
		t.Fatal("binding retained the temporary grant or implicitly loaded the file", err)
	}
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); err != nil {
		t.Fatal(err)
	}
	owner, _ := resultOwnerFromContext(writer)
	info := a.channelInfo(writer, saved, ref, nil, owner)
	if len(info.Permissions) != 2 || info.Permissions[1] != "terminal.write" || info.Availability != "terminal_granted" {
		t.Fatal("wrong effective permissions for write-only grant", info)
	}
	admitted, original, err := a.ResolveChannelWriter(writer, saved.ID, "")
	if err != nil || original != ref {
		t.Fatal("failed to capture saved writer", original, err)
	}
	withdrawn := rule
	withdrawn.Write = nil
	save(withdrawn)
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); err != nil {
		t.Fatal(err)
	}
	save(rule)
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.BeginControl(admitted, ref, controlProof(idle)); !errors.Is(err, ErrTerminalWriteGrantRequired) {
		t.Fatal("regrant revived the earlier admission", err)
	}
	bad := rule
	bad.Endpoint = "other"
	save(bad)
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); err == nil {
		t.Fatal("published a changed target")
	}
	if _, err := a.ReadSession(writer, ref, nil, 1); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("write grant allowed reading", err)
	}
	if _, err := a.BeginControl(WithCredentialGeneration(writer, config.CredentialGenerationTag("rotated")), ref, controlProof(idle)); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("other issuance used the grant", err)
	}
	approveFixtureEffect(t, a, writer, s.ID(), "write")
	active, err := a.BeginControl(writer, ref, controlProof(idle))
	if err != nil {
		t.Fatal("failed publication removed valid grant", err)
	}
	ctx := WithControlProof(writer, controlProof(active))
	if n, err := a.WriteSession(ctx, ref, session.WriteRequest{Actor: session.ActorAgent, Data: []byte("partial")}); err != nil || n != 7 {
		t.Fatal("admitted write", n, err)
	}
	rule.Write = nil
	save(rule)
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for s.State() != session.StateClosed {
		if time.Now().After(deadline) {
			t.Fatal("partially written stream remained open")
		}
		time.Sleep(time.Millisecond)
	}
	if _, ok := a.manager.Get("other"); !ok {
		t.Fatal("resource withdrawal closed an unrelated registration")
	}
}

func TestChannelTerminalAccessFencesReadsAndRetainedArchives(t *testing.T) {
	root := t.TempDir()
	catalog := config.ChannelCatalog{Path: filepath.Join(root, "channels.json")}
	manager := session.NewManager()
	defer manager.Close()
	terminal := bufferedPolicyRead{newFakeConnectedSession("board"), make(chan struct{}), make(chan struct{})}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
		t.Fatal(err)
	}
	a, err := New(Dependencies{Manager: manager, Catalog: catalog, ConfigPath: filepath.Join(root, "config.toml")})
	if err != nil {
		t.Fatal(err)
	}
	human := transferOperator(t.Context())
	saved, err := catalog.Create(human, "bench", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	info := manager.ListInfo()[0]
	const id = "CL-0123456789abcdef0123456789abcdef"
	tag := config.CredentialGenerationTag("fixture-issuer")
	reader := WithCredentialGeneration(WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: id, Kind: "agent"}), ClientAccess{}), tag)
	rule := config.TerminalAccessRule{ChannelTarget: config.ChannelTarget{Endpoint: saved.Endpoint}, Read: map[string]string{id: tag}}
	const otherID = "CL-abcdef0123456789abcdef0123456789"
	otherTag := config.CredentialGenerationTag("other-issuance")
	other := WithCredentialGeneration(WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: otherID, Kind: "agent"}), ClientAccess{}), otherTag)
	rule.Read[otherID] = otherTag
	save := func(rules map[string]config.TerminalAccessRule) {
		t.Helper()
		if err := config.Save(a.configPath, config.File{TerminalAccess: rules}); err != nil {
			t.Fatal(err)
		}
	}
	reload := func() {
		t.Helper()
		if err := a.ReloadChannelTerminalAccess(human, saved.ID); err != nil {
			t.Fatal(err)
		}
	}
	save(map[string]config.TerminalAccessRule{saved.ID: rule})
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal("unbound Host published a grant", err)
	}
	owner, _ := resultOwnerFromContext(reader)
	a.diagnostics.entries = []diagnosticEntry{{owner: owner, reference: info.Metadata.Reference, connection: a.connectionFor(info.ID),
		info: DiagnosticArchive{ID: "archive", ExpiresAt: time.Now().Add(time.Hour)}, data: []byte("contents")}}
	key := a.connectionFor(info.ID)
	if err := a.SetTemporaryTerminalAccess(human, info.ID, info.Generation, "read", id, tag); err != nil {
		t.Fatal(err)
	}
	prebind, finish, err := a.guardTerminalObservation(reader, info.ID, info.Metadata.Reference, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.BindSavedChannel(human, saved.ID, info.ID, info.Generation); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(context.Cause(prebind), ErrClientPermissionDenied) || !errors.Is(finish(), ErrClientPermissionDenied) {
		t.Fatal("binding retained a temporary observation")
	}
	otherManager := session.NewManager()
	defer otherManager.Close()
	otherHost, err := New(Dependencies{Manager: otherManager, Catalog: catalog, ConfigPath: a.configPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := otherHost.ReloadChannelTerminalAccess(human, saved.ID); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal("another Host acknowledged publication", err)
	}
	check := func(ctx context.Context, want error) {
		t.Helper()
		_, raw := a.ReadSession(ctx, info.ID, nil, 1)
		_, activity := a.ReadSessionActivity(ctx, info.Metadata.Reference, nil, 1)
		_, events := a.ReadSessionEvents(ctx, info.ID, nil, 1)
		_, _, attach := a.AttachSession(ctx, info.ID)
		_, _, detach := a.DetachSession(ctx, info.Metadata.Reference)
		for _, err := range []error{raw, activity, events, attach, detach} {
			if !errors.Is(err, want) {
				t.Fatalf("observation returned %v, want %v", err, want)
			}
		}
	}
	check(reader, ErrClientPermissionDenied)
	check(WithStdioObserver(t.Context()), ErrClientPermissionDenied)
	check(human, nil)
	if err := a.ReloadChannelTerminalAccess(reader, saved.ID); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("reader published its own rule", err)
	}
	reload()
	check(reader, nil)
	projection := a.channelInfo(reader, saved, info.Metadata.Reference, nil, owner)
	if len(projection.Permissions) != 2 || projection.Permissions[1] != "terminal.read" || projection.Availability != "terminal_granted" {
		t.Fatal("incorrect terminal permission projection", projection)
	}
	check(WithCredentialGeneration(reader, "replacement-issuance"), ErrClientPermissionDenied)
	if item, err := a.ReadDiagnostic(reader, "archive", 0, 8); err != nil || string(item.Data) != "contents" {
		t.Fatal("authorized original archive", err)
	}
	changed := rule
	changed.Endpoint = "different"
	save(map[string]config.TerminalAccessRule{saved.ID: changed})
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); err == nil {
		t.Fatal("published retargeted policy")
	}
	check(reader, nil)
	// The fake reader returns already-copied data after cancellation and a
	// fresh publication. The old call must never release those bytes or cursor.
	done := make(chan error, 1)
	ctx, stop := context.WithTimeout(reader, 5*time.Second)
	defer stop()
	go func() {
		var cursor session.OutputCursor
		chunk, err := a.ReadSession(ctx, info.ID, &cursor, 8)
		if len(chunk.Data) != 0 || chunk.Next != 0 {
			err = errors.New("revoked observation returned bytes or cursor")
		}
		done <- err
	}()
	select {
	case <-terminal.started:
	case <-ctx.Done():
		t.Fatal("read did not start")
	}
	retained, finishRetained, err := a.guardTerminalObservation(other, info.ID, info.Metadata.Reference, key)
	if err != nil {
		t.Fatal(err)
	}
	otherOnly := rule
	otherOnly.Read = map[string]string{otherID: otherTag}
	save(map[string]config.TerminalAccessRule{saved.ID: otherOnly})
	reload()
	if retained.Err() != nil || finishRetained() != nil {
		t.Fatal("revocation interrupted an independently authorized reader")
	}
	check(reader, ErrClientPermissionDenied)
	if chunk, err := a.ReadDiagnostic(reader, "archive", 0, 8); !errors.Is(err, ErrClientPermissionDenied) || len(chunk.Data) != 0 {
		t.Fatal("revoked archive", err)
	}
	save(map[string]config.TerminalAccessRule{saved.ID: rule})
	reload()
	close(terminal.release)
	if err := <-done; !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("late buffered result", err)
	}
	check(reader, nil)
	removed, ref, ok := manager.RemoveWithReference(info.ID)
	if !ok {
		t.Fatal("missing original registration")
	}
	save(map[string]config.TerminalAccessRule{saved.ID: otherOnly})
	reload()
	if _, err := a.ReadDiagnostic(reader, "archive", 0, 8); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("removed reader retained archive access during cleanup", err)
	}
	save(map[string]config.TerminalAccessRule{saved.ID: rule})
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal("retiring registration accepted a new reader", err)
	}
	if err := manager.CloseRemoved(removed, ref, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ReadDiagnostic(reader, "archive", 0, 8); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("closed binding retained archive access", err)
	}
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal("former owner acknowledged", err)
	}
}

// Grant the fixture credential on one real Manager registration. Tests that
// exercise identity, manual-only policy or control can now vary those checks
// independently from the initial terminal read permission.
func grantFixtureRead(t *testing.T, a *Application, ctx context.Context, sessionID string) context.Context {
	t.Helper()
	client := ClientIdentityFromContext(ctx)
	client.ID = "CL-1234567890abcdef1234567890abcdef"
	tag := config.CredentialGenerationTag("fixture-read-issuance")
	ctx = WithCredentialGeneration(WithClientIdentity(ctx, client), tag)
	ref, ok := a.manager.Reference(sessionID)
	gen, _ := a.manager.RegistrationIdentity(sessionID, ref)
	if !ok || gen == "" {
		t.Fatal("fixture registration missing", sessionID)
	}
	if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), sessionID, gen, "read", client.ID, tag); err != nil {
		t.Fatal(err)
	}
	return ctx
}

func TestTemporaryReaderWithdrawalAndDisconnectFenceDelivery(t *testing.T) {
	a, _, _ := instanceFixture(t)
	human := transferOperator(t.Context())
	ref, _ := a.manager.Reference("board")
	generation, _ := a.manager.RegistrationIdentity("board", ref)
	const id = "CL-0123456789abcdef0123456789abcdef"
	const otherID = "CL-abcdef0123456789abcdef0123456789"
	tag := config.CredentialGenerationTag("first-test-reader")
	otherTag := config.CredentialGenerationTag("second-test-reader")
	identity := func(id, tag string) context.Context {
		return WithCredentialGeneration(WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: id, Kind: "agent"}), ClientAccess{}), tag)
	}
	reader, other := identity(id, tag), identity(otherID, otherTag)
	for _, ctx := range []context.Context{reader, other, t.Context()} {
		if err := a.SetTemporaryTerminalAccess(ctx, "board", generation, "read", id, tag); !errors.Is(err, ErrClientPermissionDenied) {
			t.Fatal("non-manager changed temporary permission", err)
		}
	}
	if _, err := a.ReadSession(reader, "board", nil, 1); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("missing default denial", err)
	}
	for identifier, issuance := range map[string]string{id: tag, otherID: otherTag} {
		if err := a.SetTemporaryTerminalAccess(human, "board", generation, "read", identifier, issuance); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.ReadSession(identity(id, otherTag), "board", nil, 1); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("stale issuance admitted", err)
	}
	guard := func(ctx context.Context) (context.Context, func() error) {
		t.Helper()
		active, finish, err := a.GuardTerminalReadCall(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		return active, finish
	}
	active, finish := guard(reader)
	retained, finishOther := guard(other)
	stdio, finishStdio := guard(WithStdioObserver(t.Context()))
	if err := a.SetTemporaryTerminalAccess(human, "board", generation, "read", id, ""); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(context.Cause(active), ErrClientPermissionDenied) || retained.Err() != nil || stdio.Err() != nil {
		t.Fatal("withdrawal did not isolate affected observations")
	}
	if err := a.SetTemporaryTerminalAccess(human, "board", generation, "read", id, tag); err != nil || !errors.Is(finish(), ErrClientPermissionDenied) {
		t.Fatal("regrant released revoked observation", err)
	}
	if err := finishStdio(); err != nil {
		t.Fatal("local stdio observation interrupted", err)
	}
	removed, ok := a.manager.Remove("board")
	if !ok || removed.Close() != nil {
		t.Fatal("could not close temporary registration")
	}
	if !errors.Is(finishOther(), ErrClientPermissionDenied) {
		t.Fatal("disconnect allowed a queued observation to be delivered")
	}
	next := newFakeConnectedSession("board")
	if err := next.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.Register(next); err != nil {
		t.Fatal(err)
	}
	if err := a.SetTemporaryTerminalAccess(human, "board", generation, "read", id, tag); !errors.Is(err, session.ErrResourceBindingConflict) {
		t.Fatal("successor accepted stale publication", err)
	}
	if _, err := a.ReadSession(other, "board", nil, 1); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("successor inherited permission", err)
	}
}
