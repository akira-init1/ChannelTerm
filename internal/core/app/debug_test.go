package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestControlRecoveryRequiresOriginalDebugRegistration(t *testing.T) {
	a, terminal := newSerialTestApplication(t)
	ref, ok := a.manager.Reference(terminal.ID())
	if !ok {
		t.Fatal("missing registration")
	}
	run := &debugRun{terminal: terminal, reference: ref, owner: "private-worker", state: "closed"}
	a.debug.runs = map[string]*debugRun{"fixture": run}
	lease := SessionLease{SessionID: terminal.ID(), Owner: run.owner, sessionReference: ref}
	if !a.stopControlDebug(lease) {
		t.Fatal("lost verified completion for the original run")
	}
	lease.sessionReference = "another-registration"
	if a.stopControlDebug(lease) {
		t.Fatal("old recovery was credited to another registration")
	}
	lease.sessionReference = ref
	run.state = "failed"
	if a.stopControlDebug(lease) {
		t.Fatal("failed debugger claimed restoration")
	}
}

func TestDebugLeaseExpiryFailsClosedWithoutActiveWrite(t *testing.T) {
	c := newLeaseCoordinatorWithTTL(10 * time.Millisecond)
	expired := make(chan bool, 1)
	c.onLoss = func(_ SessionLease, abort bool) { expired <- abort }
	if _, e := c.acquire("s", "debug-owner", LeaseTypeDebug); e != nil {
		t.Fatal(e)
	}
	if abort := <-expired; !abort {
		t.Fatal("debug expiry did not require Session close")
	}
	wrote := false
	if _, e := c.write(t.Context(), "s", clientLeaseOwner(""), "s", func() (int, error) { wrote = true; return 1, nil }); !errors.Is(e, ErrSessionBusy) || wrote {
		t.Fatalf("write reopened after expiry: %v", e)
	}
	if _, e := c.acquire("s", "new", LeaseTypeTerminal); !errors.Is(e, ErrSessionBusy) {
		t.Fatalf("lease reopened after expiry: %v", e)
	}
}
func TestDebugLeaseRenewAndConflict(t *testing.T) {
	c := newLeaseCoordinatorWithTTL(time.Minute)
	t.Cleanup(func() { c.remove("s") })
	l, e := c.acquire("s", "owner", LeaseTypeDebug)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.acquire("s", "other", LeaseTypeDebug); !errors.Is(e, ErrSessionBusy) {
		t.Fatal(e)
	}
	// Model a partially consumed lease without relying on wall-clock resolution.
	c.mu.Lock()
	l.ExpiresAt = l.ExpiresAt.Add(-30 * time.Second)
	c.leases["s"] = l
	c.scheduleExpiryLocked(l)
	c.mu.Unlock()
	n, e := c.renew("s", "", clientLeaseOwner("owner"), nil)
	if e != nil || !n.ExpiresAt.After(l.ExpiresAt) {
		t.Fatalf("renew: %v %v", n, e)
	}
	if _, e = c.renew("s", "", clientLeaseOwner("other"), nil); !errors.Is(e, ErrLeaseNotOwned) {
		t.Fatal(e)
	}
	c.remove("s")
}
func TestDebugCommandsRejectRawAndMultipleInferiors(t *testing.T) {
	for _, q := range [][2]string{{"console", "shell rm"}, {"add-inferior", ""}, {"thread", "1 --all"}, {"evaluate", "x\n-exec-continue"}, {"continue", "--all"}, {"break_insert", ""}} {
		if _, e := debugMICommand(q[0], q[1]); e == nil {
			t.Fatalf("accepted %v", q)
		}
	}
	cmd, e := debugMICommand("evaluate", `x\";continue`)
	if e != nil || strings.Contains(cmd, "\n") {
		t.Fatalf("quote: %q %v", cmd, e)
	}
}
func TestDebugOwnerAndLostEventCursor(t *testing.T) {
	a, terminal := bridgeFixture(t)
	r := &debugRun{principal: resultOwner{local: true}, request: DebugStartRequest{Owner: strings.Repeat("a", 32)}, id: "debug", terminal: terminal, state: "closed", changed: make(chan struct{})}
	a.debug.runs = map[string]*debugRun{"debug": r}
	if _, e := a.debug.get("debug", "wrong"); e == nil {
		t.Fatal("bad owner accepted")
	}
	r.next = 1000
	r.events = []DebugEvent{{Sequence: 999}}
	if _, e := a.ReadDebugEvents(WithLocalOperator(t.Context()), "debug", r.request.Owner, 0); e == nil || !strings.Contains(e.Error(), "cursor") {
		t.Fatal("lost events silently skipped")
	}
	if _, e := a.ReadDebugEvents(WithLocalOperator(t.Context()), "debug", r.request.Owner, 1001); e == nil || !strings.Contains(e.Error(), "cursor") {
		t.Fatal("future cursor accepted")
	}
}

func TestManagedDebugCallsRecheckWriterBeforeCommandRetryOrStop(t *testing.T) {
	a, target := bridgeFixture(t)
	agent := controlTestWriter(t, a, target.ID())
	idle, err := a.SessionControl(agent, target.ID())
	if err != nil {
		t.Fatal(err)
	}
	active, err := a.BeginControl(agent, target.ID(), controlProof(idle))
	if err != nil {
		t.Fatal(err)
	}
	writer := WithControlProof(agent, controlProof(active))
	ref, _ := a.manager.Reference(target.ID())
	principal, _ := resultOwnerFromContext(writer)
	r := &debugRun{
		principal: principal, clientIdentity: ClientIdentityFromContext(writer), app: a,
		id: "DBG-fixture", request: DebugStartRequest{Owner: "fixture-management"}, owner: "fixture-lease",
		terminal: target, reference: ref, connection: a.connectionFor(ref),
		state: "stopped", expires: time.Now().Add(time.Minute), changed: make(chan struct{}),
		commands: make(map[string]debugCommandResult),
	}
	if _, err := a.acquireSessionLease(writer, target, ref, r.owner, LeaseTypeDebug, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.releaseTaskLease(target, ref, r.owner) })
	a.debug.runs = map[string]*debugRun{r.id: r}
	q := DebugCommandRequest{DebugID: r.id, Owner: r.request.Owner, RequestID: "cached", Action: "renew"}
	if result, err := a.DebugCommand(writer, q); err != nil || result.Class != "done" {
		t.Fatalf("authorized command: %+v, %v", result, err)
	}
	expiry := r.status().ExpiresAt
	for _, tc := range []struct {
		ctx  context.Context
		want error
	}{
		{t.Context(), ErrControlRequired},
		{WithLocalOperator(t.Context()), ErrClientPermissionDenied},
		{WithCredentialGeneration(writer, "new-issuance"), ErrClientPermissionDenied},
		{WithClientAccess(writer, ClientAccess{}), ErrDevicePermissionDenied},
		{controlTestClient(t, a, fixtureWriterID, "agent"), ErrClientInstance},
		{WithControlProof(writer, controlProof(idle)), ErrControlStale},
	} {
		if got, err := a.DebugCommand(tc.ctx, q); !errors.Is(err, tc.want) || got.Class != "" {
			t.Fatalf("cached command: %+v, %v; want %v", got, err, tc.want)
		}
		if got, err := a.StopDebug(tc.ctx, r.id, q.Owner, false); !errors.Is(err, tc.want) || got.DebugID != "" {
			t.Fatalf("stop: %+v, %v; want %v", got, err, tc.want)
		}
	}
	r.op.Lock()
	done := make(chan error, 1)
	go func() {
		next := q
		next.RequestID = "queued"
		_, err := a.DebugCommand(writer, next)
		done <- err
	}()
	for deadline := time.Now().Add(2 * time.Second); ; {
		a.access.mu.Lock()
		waiting := len(a.access.calls) > 0
		a.access.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			r.op.Unlock()
			<-done
			t.Fatal("queued command did not register with the endpoint")
		}
		time.Sleep(time.Millisecond)
	}
	a.applyConnectionPolicy(r.connection, true)
	a.applyConnectionPolicy(r.connection, false)
	r.op.Unlock()
	if err := <-done; !errors.Is(err, ErrManualOnly) {
		t.Fatal("queued command survived revocation", err)
	}
	if !r.status().ExpiresAt.Equal(expiry) || len(r.commands) != 1 || r.status().State != "stopped" || len(target.writtenData()) != 0 {
		t.Fatal("denied call changed the original run")
	}
	if record, err := a.DebugCommand(writer, q); err != nil || record.Class != "done" || !r.status().ExpiresAt.Equal(expiry) {
		t.Fatal("authorized retry failed or extended the heartbeat", err)
	}
	r.mu.Lock()
	r.expires = time.Now().Add(-time.Second)
	r.mu.Unlock()
	if record, err := a.DebugCommand(writer, q); err == nil || record.Class != "" {
		t.Fatal("expired debug heartbeat returned a cached command")
	}
}

func TestManagedDebugRejectsUnscopedProgramSelectionBeforeTargetLookup(t *testing.T) {
	a, terminal := bridgeFixture(t)
	agent := controlTestWriter(t, a, terminal.ID())
	manager := controlTestClient(t, a, "operator", "user")
	principal := ClientIdentityFromContext(manager)
	child := principal
	child.ParentInstanceID = "parent"
	scoped := manager.Value(instanceProofKey{}).(InstanceProof)
	scoped.UseID = "bounded-use"
	for _, ctx := range []context.Context{
		agent, WithClientAccess(manager, ClientAccess{Write: true}),
		WithClientIdentity(manager, child), WithInstanceProof(manager, scoped),
	} {
		for _, target := range []string{terminal.ID(), "missing"} {
			for _, pid := range []int{0, 42} {
				q := DebugStartRequest{SessionID: target, Owner: strings.Repeat("o", 32), RequestID: "denied", ELF: "/test/program", PID: pid}
				if got, err := a.StartDebug(ctx, q); !errors.Is(err, ErrManagedDebugTargetRequired) || got != (DebugStatus{}) {
					t.Fatal("managed target admission", got, err)
				}
			}
		}
	}
	if len(a.debug.runs) != 0 || len(terminal.writtenData()) != 0 {
		t.Fatal("denied request retained a run or wrote to the terminal")
	}
}

func TestDebugStartRetryBelongsToOriginalInstance(t *testing.T) {
	a, target := bridgeFixture(t)
	first := controlTestClient(t, a, "fixture-debug-owner", "user")
	next := controlTestClient(t, a, "fixture-debug-owner", "user")
	view, err := a.SessionControl(first, target.ID())
	if err != nil {
		t.Fatal(err)
	}
	q := DebugStartRequest{SessionID: target.ID(), RequestID: "failed-setup", Owner: strings.Repeat("x", 32)}
	original := WithControlProof(first, controlProof(view))
	status, setupErr := a.StartDebug(original, q)
	if setupErr == nil || status.DebugID == "" || status.State != "failed" {
		t.Fatal("missing retained setup failure", status, setupErr)
	}
	if got, err := a.StartDebug(original, q); err == nil || got.DebugID != status.DebugID {
		t.Fatal("authorized retry lost original outcome", got, err)
	}
	// The same manager and instance may also present a narrower operation
	// proof. It must not recover retained MI data or control the original run.
	proof := original.Value(instanceProofKey{}).(InstanceProof)
	use, err := a.SetClientUse(original, proof, "test-operation", target.ID(), "operation")
	if err != nil {
		t.Fatal(err)
	}
	proof.UseID = use.ID
	scoped, err := a.BindClientInstance(WithInstanceProof(original, proof), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := a.ReadDebugEvents(scoped, status.DebugID, q.Owner, 0); !errors.Is(err, ErrManagedDebugTargetRequired) || len(got.Events) != 0 {
		t.Fatal("scoped proof read retained debug events", got, err)
	}
	if got, err := a.StopDebug(scoped, status.DebugID, q.Owner, false); !errors.Is(err, ErrManagedDebugTargetRequired) || got.DebugID != "" {
		t.Fatal("scoped proof reached stop", got, err)
	}
	if got, err := a.DebugCommand(scoped, DebugCommandRequest{DebugID: status.DebugID, Owner: q.Owner, RequestID: "scoped", Action: "renew"}); !errors.Is(err, ErrManagedDebugTargetRequired) || got.Class != "" {
		t.Fatal("scoped proof reached command", got, err)
	}
	if got, err := a.StartDebug(WithControlProof(next, controlProof(view)), q); !errors.Is(err, ErrClientInstance) || got.DebugID != "" {
		t.Fatal("another instance recovered the original setup outcome", got, err)
	}
}

func TestDebugEventsAfterDisconnectRequireOriginalInstanceAndEndpointAccess(t *testing.T) {
	a, _, _ := instanceFixture(t)
	creator := controlTestClient(t, a, "CL-agent", "agent")
	other := controlTestClient(t, a, "CL-agent", "agent")
	terminal, reference, _ := a.manager.GetWithReference("board")
	expires := time.Now().Add(time.Minute)
	principal, _ := resultOwnerFromContext(creator)
	r := &debugRun{principal: principal,
		id: "debug", request: DebugStartRequest{Owner: strings.Repeat("a", 32)},
		terminal: terminal, reference: reference, connection: connectionKey("serial", "COM8"),
		clientIdentity: ClientIdentityFromContext(creator), state: "running", expires: expires,
		changed: make(chan struct{}), finished: make(chan struct{}),
	}
	a.debug.runs = map[string]*debugRun{r.id: r}
	read := func(ctx context.Context) (DebugEvents, error) {
		return a.ReadDebugEvents(ctx, r.id, r.request.Owner, 0)
	}
	if _, err := read(creator); !errors.Is(err, ErrControlRequired) {
		t.Fatalf("live read without control: %v", err)
	}
	// Transport Close and the monitor's final event are separate transitions.
	// The closed registration can still exist without a live control proof.
	if err := terminal.Close(); err != nil {
		t.Fatal(err)
	}
	waiting, stopWaiting := context.WithTimeout(creator, 40*time.Millisecond)
	defer stopWaiting()
	if _, err := read(waiting); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("closed transport still awaiting final debug event: %v", err)
	}
	a.manager.Remove(reference)
	cancelled, cancel := context.WithCancel(creator)
	cancel()
	if _, err := read(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait for pending failure: %v", err)
	}
	r.transition("failed", errors.New("disconnected"))
	close(r.finished)
	replacement := newFakeConnectedSession("board")
	if err := replacement.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.Register(replacement); err != nil {
		t.Fatal(err)
	}
	page, err := read(creator)
	if err != nil || page.Status.State != "failed" || len(page.Events) != 1 || page.Events[0].Record.Class != "failed" || !page.Status.ExpiresAt.Equal(expires) {
		t.Fatalf("retained failure: %+v, %v", page, err)
	}
	if _, err := read(WithCredentialGeneration(creator, "reissued")); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatalf("reissued credential read original failure: %v", err)
	}
	if _, err := read(other); !errors.Is(err, ErrClientInstance) {
		t.Fatalf("different instance of same client: %v", err)
	}
	if _, err := a.ReadDebugEvents(creator, r.id, "wrong owner", 0); err == nil {
		t.Fatal("retained events disclosed to wrong owner")
	}
	if _, err := read(WithClientAccess(creator, ClientAccess{})); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatalf("revoked write grant: %v", err)
	}
	a.applyConnectionPolicy(r.connection, true)
	if _, err := read(creator); !errors.Is(err, ErrManualOnly) {
		t.Fatalf("protected endpoint: %v", err)
	}
}
