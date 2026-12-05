package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func controlTestClient(t *testing.T, a *Application, id, kind string) context.Context {
	t.Helper()
	ctx := WithClientAccess(WithClientIdentity(context.Background(), session.ClientIdentity{ID: id, Kind: kind, Name: id}), ClientAccess{Write: true, Manage: true})
	ctx = WithCredentialGeneration(ctx, config.CredentialGenerationTag("control-test-issuance"))
	_, proof, err := a.RegisterClientInstance(ctx, InstanceRegistration{Name: id, Entry: "test"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = a.BindClientInstance(WithInstanceProof(ctx, proof), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	return ExternalControl(ctx)
}

const fixtureWriterID = "CL-00000000000000000000000000000001"

func grantFixtureWriter(t *testing.T, a *Application, ctx context.Context, target string) {
	t.Helper()
	ref, _ := a.manager.Reference(target)
	generation, _ := a.manager.RegistrationIdentity(target, ref)
	if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), target, generation, "write", ClientIdentityFromContext(ctx).ID, credentialGeneration(ctx)); err != nil {
		t.Fatal(err)
	}
	approveFixtureEffect(t, a, ctx, target, "write")
}

// Low-level control fixtures supply the already authenticated fixture issuance.
// HTTP management and the real credential registry are covered separately.
func approveFixtureEffect(t *testing.T, a *Application, agent context.Context, target, effect string) {
	t.Helper()
	human := transferOperator(t.Context())
	if _, err := a.ManageMasterValve(human, "open"); err != nil {
		t.Fatal(err)
	}
	ref, _ := a.manager.Reference(target)
	gen, _ := a.manager.RegistrationIdentity(target, ref)
	q := CollaborationRequest{AgentID: ClientIdentityFromContext(agent).ID, SessionID: target, Registration: gen, Effects: []string{"terminal." + effect}, Duration: "manual"}
	if _, err := a.startCollaboration(human, q, credentialGeneration(agent)); err != nil {
		t.Fatal(err)
	}
}

func controlTestWriter(t *testing.T, a *Application, target string) context.Context {
	t.Helper()
	ctx := controlTestClient(t, a, fixtureWriterID, "agent")
	grantFixtureWriter(t, a, ctx, target)
	return ctx
}

func controlProof(v ControlStatus) ControlProof {
	return ControlProof{Version: v.Version, OperationID: v.OperationID}
}

func TestLeaseMutationsRequireLiveAuthorizedController(t *testing.T) {
	a, _, _ := instanceFixture(t)
	writer := controlTestClient(t, a, "CL-writer", "user")
	idle, err := a.SessionControl(writer, "board")
	if err != nil {
		t.Fatal(err)
	}
	owner := "private-owner"
	credential := WithClientIdentity(t.Context(), session.ClientIdentity{ID: "CL-read", Kind: "agent"})
	readOnly := WithClientAccess(credential, ClientAccess{})
	unbound := WithClientAccess(credential, ClientAccess{Write: true})
	for _, tc := range []struct {
		ctx  context.Context
		want error
	}{{t.Context(), ErrControlRequired}, {readOnly, ErrDevicePermissionDenied}, {unbound, ErrControlRequired}} {
		if _, err := a.AcquireLease(tc.ctx, "board", owner, LeaseTypeTerminal); !errors.Is(err, tc.want) {
			t.Fatalf("unauthorized acquire: got %v, want %v", err, tc.want)
		}
	}
	lease, err := a.AcquireLease(WithControlProof(writer, controlProof(idle)), "board", owner, LeaseTypeTerminal)
	if err != nil {
		t.Fatal(err)
	}
	other := WithControlProof(controlTestClient(t, a, "CL-writer", "user"), lease.Control)
	active := WithControlProof(writer, lease.Control)
	for _, ctx := range []context.Context{t.Context(), readOnly, unbound, other, writer} {
		if _, err := a.RenewLease(ctx, "board", owner); err == nil {
			t.Fatal("unauthorized renewal accepted")
		}
		if err := a.ReleaseLease(ctx, "board", owner); err == nil {
			t.Fatal("unauthorized release accepted")
		}
	}
	current, err := a.RenewLease(active, "board", owner)
	if err != nil || current.ExpiresAt.Before(lease.ExpiresAt) || current.Client != lease.Client {
		t.Fatalf("owner could not renew its lease: %v", err)
	}
	if err := a.ReleaseLease(active, "board", owner); err != nil {
		t.Fatal(err)
	}
}

// Signal after the caller's initial cancellation check has captured its result.
type checkedLeaseContext struct {
	context.Context
	once    sync.Once
	checked chan struct{}
}

func (c *checkedLeaseContext) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.checked) })
	return err
}

func TestCancelledLeaseMutationCannotPassWriteGate(t *testing.T) {
	for _, action := range []string{"acquire", "renew", "release"} {
		t.Run(action, func(t *testing.T) {
			a, _, _ := instanceFixture(t)
			operator := WithLocalOperator(t.Context())
			var before SessionLease
			if action != "acquire" {
				var err error
				before, err = a.AcquireLease(operator, "board", "owner", LeaseTypeTerminal)
				if err != nil {
					t.Fatal(err)
				}
				defer a.ReleaseLease(operator, "board", "owner")
			}
			ctx, cancel := context.WithCancel(operator)
			defer cancel()
			checked := &checkedLeaseContext{Context: ctx, checked: make(chan struct{})}
			gate, releaseGate := a.leases.borrowGate("board")
			defer releaseGate()
			gate.Lock()
			done := make(chan error, 1)
			go func() {
				var err error
				switch action {
				case "acquire":
					_, err = a.AcquireLease(checked, "board", "owner", LeaseTypeTerminal)
				case "renew":
					_, err = a.RenewLease(checked, "board", "owner")
				case "release":
					err = a.ReleaseLease(checked, "board", "owner")
				}
				done <- err
			}()
			<-checked.checked
			cancel()
			gate.Unlock()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("queued %s returned %v", action, err)
			}
			after, exists, err := a.LeaseStatus("board")
			if err != nil || exists != (action != "acquire") || after != before {
				t.Fatalf("cancelled %s changed the lease (exists=%v, err=%v)", action, exists, err)
			}
		})
	}
}

func TestSessionWriteRequiresPrincipalEvenWithLease(t *testing.T) {
	a, _, _ := instanceFixture(t)
	request := session.WriteRequest{Actor: session.ActorUser, Data: []byte("test")}
	ctx := t.Context()
	identity := WithClientIdentity(ctx, session.ClientIdentity{ID: "reader", Kind: "user"})
	for _, leased := range []bool{false, true} {
		if leased {
			if _, err := a.AcquireLease(WithLocalOperator(t.Context()), "board", "owned", LeaseTypeTerminal); err != nil {
				t.Fatal(err)
			}
		}
		for _, tc := range []struct {
			ctx  context.Context
			want error
		}{
			{ctx, ErrControlRequired},
			{WithLocalOperator(WithClientAccess(ctx, ClientAccess{Write: true})), ErrControlRequired},
			{WithClientAccess(identity, ClientAccess{}), ErrDevicePermissionDenied},
			{WithClientAccess(identity, ClientAccess{Write: true}), ErrControlRequired},
		} {
			var n int
			var err error
			if leased {
				n, err = a.WriteSessionWithLease(tc.ctx, "board", "owned", request)
			} else {
				n, err = a.WriteSession(tc.ctx, "board", request)
			}
			if n != 0 || !errors.Is(err, tc.want) {
				t.Fatalf("leased=%v wrote %d, got %v, want %v", leased, n, err, tc.want)
			}
		}
	}
}

func TestControlRequiresVersionAndExplicitAgentScope(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "CL-human", "user")
	agent := controlTestWriter(t, a, "board")
	v, err := a.SessionControl(user, "board")
	if err != nil {
		t.Fatal(err)
	}
	write := func(ctx context.Context) error {
		_, err := a.WriteSession(ctx, "board", session.WriteRequest{Actor: "user", Data: []byte("x")})
		return err
	}
	if !errors.Is(write(user), ErrControlRequired) {
		t.Fatal("old writer admitted")
	}
	if !errors.Is(write(WithControlProof(agent, controlProof(v))), ErrControlRequired) {
		t.Fatal("agent bypassed explicit scope")
	}
	active, err := a.BeginControl(agent, "board", controlProof(v))
	if err != nil {
		t.Fatal(err)
	}
	if err = write(WithControlProof(agent, controlProof(active))); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(write(WithControlProof(user, controlProof(active))), ErrControlBusy) {
		t.Fatal("human bypassed active AI")
	}
	_, err = a.EndControl(agent, "board", controlProof(active))
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(write(WithControlProof(agent, controlProof(active))), ErrControlStale) {
		t.Fatal("old operation replayed")
	}
}

func TestAgentOperationHandsControlBackBeforeNextWrite(t *testing.T) {
	for _, leased := range []bool{false, true} {
		a, _, _ := instanceFixture(t)
		agent := controlTestWriter(t, a, "board")
		human := controlTestClient(t, a, "CL-human", "user")
		idle, _ := a.SessionControlProof(agent, "board")
		active, err := a.BeginOperationControl(agent, "board", idle)
		if err != nil {
			t.Fatal(err)
		}
		writer := WithControlProof(agent, controlProof(active))
		payload := session.WriteRequest{Actor: "agent", Data: []byte("x")}
		if leased {
			lease, err := a.AcquireLease(writer, "board", "test-agent", LeaseTypeTerminal)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.WriteSessionWithLease(writer, "board", lease.Owner, payload); err != nil {
				t.Fatal(err)
			}
			if err := a.ReleaseLease(writer, "board", lease.Owner); err != nil {
				t.Fatal(err)
			}
		} else if _, err := a.WriteSession(writer, "board", payload); err != nil {
			t.Fatal(err)
		}
		released, err := a.SessionControl(human, "board")
		if err != nil || released.State != "idle" || released.Version == active.Version {
			t.Fatalf("after completion: %+v %v", released, err)
		}
		if _, err := a.WriteSession(writer, "board", payload); !errors.Is(err, ErrControlStale) {
			t.Fatalf("stale agent: %v", err)
		}
		if _, err := a.WriteSession(WithControlProof(human, controlProof(released)), "board", session.WriteRequest{Actor: "user", Data: []byte("y")}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExplicitOperationControlsOnlyItsOwnScopeAndWait(t *testing.T) {
	a, _, _ := instanceFixture(t)
	root := controlTestWriter(t, a, "board")
	proof := root.Value(instanceProofKey{}).(InstanceProof)
	bind := func(label string) (context.Context, InstanceUse) {
		t.Helper()
		use, err := a.SetClientUse(root, proof, label, "board", "operation")
		if err != nil {
			t.Fatal(err)
		}
		captured := proof
		captured.UseID = use.ID
		ctx, err := a.BindClientInstance(WithInstanceProof(root, captured), "mcp")
		if err != nil {
			t.Fatal(err)
		}
		return ctx, use
	}
	first, use := bind("first")
	sibling, _ := bind("sibling")
	human := controlTestClient(t, a, "CL-human", "user")
	initial, err := a.SessionControl(human, "board")
	if err != nil {
		t.Fatal(err)
	}
	active, err := a.BeginControl(first, "board", controlProof(initial))
	if err != nil {
		t.Fatal(err)
	}
	key := controlProof(active)
	if _, err := a.RenewControl(sibling, "board", key); err == nil {
		t.Error("sibling renewed another operation's control")
	}
	ticket, err := a.DelegateClientInstance(root, proof, use.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, child, err := a.RegisterClientInstance(root, InstanceRegistration{Name: "child", Entry: "cli", Delegation: ticket})
	if err != nil {
		t.Fatal(err)
	}
	delegated, err := a.BindClientInstance(WithInstanceProof(root, child), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.CheckSessionControl(WithControlProof(delegated, key), "board"); err != nil {
		t.Fatal("valid parent delegation", err)
	}
	lease, err := a.AcquireLease(WithControlProof(first, key), "board", "original-owner", LeaseTypeTerminal)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ReleaseLease(WithControlProof(sibling, key), "board", lease.Owner); err == nil {
		t.Error("sibling released original lease")
	} else if err := a.ReleaseLease(WithControlProof(first, key), "board", lease.Owner); err != nil {
		t.Fatal(err)
	}
	if _, err := a.TakeControl(human, "board", key); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.InterruptedTaskNotice(sibling, "board", key); ok {
		t.Error("sibling received original wait")
	}
	if _, err := a.WaitForHuman(sibling, "board", key); !errors.Is(err, ErrControlStale) {
		t.Fatal("sibling subscribed to wait", err)
	}
	if _, ok := a.InterruptedTaskNotice(first, "board", key); !ok {
		t.Error("original operation lost wait")
	}
}

func TestControlTakeoverPinsHumanAndRequiresExplicitAllow(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "CL-human", "user")
	other := controlTestClient(t, a, "CL-human", "user")
	agent := controlTestWriter(t, a, "board")
	v, _ := a.SessionControl(user, "board")
	active, err := a.BeginControl(agent, "board", controlProof(v))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.TakeControl(agent, "board", controlProof(active)); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("agent became human", err)
	}
	result, err := a.TakeControl(user, "board", controlProof(active))
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Second); result.Status == "stopping" && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
		result, err = a.ControlOutcome(user, "board", controlProof(active))
	}
	if err != nil || result.Status != "taken_over" || result.Recovery != "restored" || result.RetryAllowed {
		t.Fatalf("%+v %v", result, err)
	}
	human, _ := a.SessionControl(user, "board")
	operator := transferOperator(t.Context())
	rows, err := a.ManageCollaborations(operator, config.ClientStore{}, CollaborationRequest{Action: "list"})
	if err != nil || len(rows) != 1 || rows[0].State != "paused" {
		t.Fatal("takeover did not pause approval", rows, err)
	}
	if _, err = a.ManageCollaborations(operator, config.ClientStore{}, CollaborationRequest{Action: "resume", ID: rows[0].ID}); err != nil {
		t.Fatal(err)
	}
	if _, err = a.BeginControl(agent, "board", controlProof(human)); !errors.Is(err, ErrAgentPaused) {
		t.Fatal(err)
	}
	if _, err = a.WriteSession(WithControlProof(other, controlProof(human)), "board", session.WriteRequest{Actor: "user", Data: []byte("x")}); !errors.Is(err, ErrControlBusy) {
		t.Fatal("another window silently took over", err)
	}
	if _, err := a.AllowAI(other, "board", controlProof(human)); !errors.Is(err, ErrControlBusy) {
		t.Fatalf("different human instance resumed the Agent: %v", err)
	}
	allowed, err := a.AllowAI(user, "board", controlProof(human))
	if err != nil || allowed.AIPaused {
		t.Fatal(err)
	}
	newScope, err := a.BeginControl(agent, "board", controlProof(allowed))
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := a.TakeControl(user, "board", controlProof(active))
	if err != nil || duplicate.Status != "taken_over" {
		t.Fatal(err)
	}
	current, _ := a.SessionControl(user, "board")
	if current.OperationID != newScope.OperationID {
		t.Fatal("late duplicate stopped successor")
	}
}

func TestPTYTakeoverPreservesSSHWorkersAcrossRegistrationReplacement(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "CL-human", "user")
	const id = "ssh-board"
	register := func(endpoint string) {
		stream := newFakeConnectedSession(id)
		if err := stream.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := a.manager.RegisterWithMetadata(stream, session.SessionMetadata{Transport: "ssh", Endpoint: endpoint}); err != nil {
			t.Fatal(err)
		}
	}
	const original = "fixture@original.invalid:22"
	const replacement = "fixture@replacement.invalid:22"
	register(original)
	agent := controlTestWriter(t, a, id)
	ref, _ := a.manager.Reference(id)
	idle, err := a.SessionControl(user, ref)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := a.BeginControl(agent, ref, controlProof(idle))
	if err != nil {
		t.Fatal(err)
	}
	addWorker := func(name, endpoint string) context.Context {
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		a.transfers.mu.Lock()
		defer a.transfers.mu.Unlock()
		if a.transfers.runs == nil {
			a.transfers.runs = make(map[string]*transferRun)
		}
		a.transfers.runs[name] = &transferRun{cancel: cancel, connection: connectionKey("ssh", endpoint),
			status: TransferStatus{Client: ClientIdentityFromContext(agent)}}
		return ctx
	}
	first := addWorker("first", original)
	unrelated := addWorker("unrelated", replacement)
	var later context.Context
	a.leases.mu.Lock()
	a.leases.controls.entries[ref].cancel = func(error) {
		// Reconnect before worker cleanup, including new work on the old login.
		stream, ok := a.manager.Remove(ref)
		if !ok {
			t.Fatal("original registration disappeared")
		}
		_ = stream.Close()
		register(replacement)
		later = addWorker("later", original)
	}
	a.leases.mu.Unlock()
	if _, err := a.TakeControl(user, ref, controlProof(scope)); err != nil {
		t.Fatal(err)
	}
	if first.Err() != nil || unrelated.Err() != nil || later == nil || later.Err() != nil {
		t.Fatal("terminal takeover interrupted an independent SSH worker")
	}
}

func TestControlUnknownRawRecoveryClosesOnlyCapturedSession(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "CL-human", "user")
	agent := controlTestWriter(t, a, "board")
	v, _ := a.SessionControlProof(agent, "board")
	active, err := a.BeginControl(agent, "board", v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.WriteSession(WithControlProof(agent, controlProof(active)), "board", session.WriteRequest{Actor: "agent", Data: []byte("run-background\n")}); err != nil {
		t.Fatal(err)
	}
	result, err := a.TakeControl(user, "board", controlProof(active))
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Second); result.Status == "stopping" && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
		result, err = a.ControlOutcome(user, "board", controlProof(active))
	}
	if err != nil || result.Recovery != "session_closed" || result.Status != "failed" {
		t.Fatalf("false recovery: %+v %v", result, err)
	}
	original := controlProof(active)
	receipt, err := a.ControlOutcome(agent, "board", original)
	if err != nil || receipt.Recovery != result.Recovery || receipt.RequestedBy != (session.ClientIdentity{}) {
		t.Fatalf("original writer's receipt = %+v, %v", receipt, err)
	}
	next := newFakeConnectedSession("board")
	if err := next.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = a.SessionControl(user, "board"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatal("unknown shell was re-enabled", err)
	}
	if err := a.manager.Register(next); err != nil {
		t.Fatal(err)
	}
	reader := grantFixtureRead(t, a, WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{Kind: "agent"}), ClientAccess{}), "board")
	if view, err := a.SessionControl(reader, "board"); err != nil || view.State != "idle" || view.Version == original.Version {
		t.Fatal("successor observer did not receive its own snapshot", view, err)
	}
	for _, denied := range []context.Context{reader, WithCredentialGeneration(agent, "replacement-issuance")} {
		for _, key := range []ControlProof{original, {Version: "absent"}} {
			if got, err := a.ControlOutcome(denied, "board", key); err != errControlResultUnavailable || got != (ControlResult{}) {
				t.Fatal("foreign result distinguishable from unknown key", got, err)
			}
		}
	}
	scoped, finish, err := a.GuardSessionCall(user, "board")
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	if _, err := a.ControlOutcome(scoped, "board", original); err != errControlResultUnavailable {
		t.Fatal("successor scope inspected original outcome", err)
	}
	if got, err := a.ControlOutcome(user, "board", original); err != nil || got != result {
		t.Fatal("successor displaced original operator receipt", got, err)
	}
}

func waitControlOutcome(t *testing.T, a *Application, ctx context.Context, p ControlProof) ControlResult {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		r, err := a.ControlOutcome(ctx, "board", p)
		if err == nil && r.Status != "stopping" {
			return r
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("control recovery did not finish")
	return ControlResult{}
}

func controlTestCommandAgent(t *testing.T, a *Application) context.Context {
	t.Helper()
	agent := controlTestClient(t, a, fixtureWriterID, "agent")
	ref, _ := a.manager.Reference("board")
	generation, _ := a.manager.RegistrationIdentity("board", ref)
	if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), "board", generation, "exec", fixtureWriterID, credentialGeneration(agent)); err != nil {
		t.Fatal(err)
	}
	approveFixtureEffect(t, a, agent, "board", "exec")
	return agent
}

func TestControlManagedCommandTakeoverRestoresBeforeHumanWrites(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "CL-human", "user")
	agent := controlTestCommandAgent(t, a)
	terminal, _ := a.session("board")
	fake := terminal.(*fakeConnectedSession)
	started := make(chan struct{})
	var token string
	fake.onWrite = func(q session.WriteRequest) {
		if len(q.Data) == 1 && q.Data[0] == 3 {
			fake.emitOutput([]byte("\x1d\x1c" + token + ":130\x1c\x1droot# "))
			return
		}
		fake.mu.Lock()
		for _, e := range fake.events {
			if e.Type == session.EventTerminalCommandStarted {
				token = strings.TrimPrefix(e.Metadata["command_id"].(string), "CMD-")
			}
		}
		fake.mu.Unlock()
		fake.emitOutput([]byte("\x1e\x1f" + token + "\x1f\x1e"))
		close(started)
	}
	initial, _ := a.SessionControlProof(agent, "board")
	done := make(chan error, 1)
	go func() {
		_, err := a.ExecuteTerminalCommand(WithControlProof(agent, initial), "board", "sleep 60")
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("command not started")
	}
	active, _ := a.SessionControl(user, "board")
	if _, err := a.TakeControl(user, "board", controlProof(active)); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, ErrControlInterrupted) {
		t.Fatal("lost interruption cause", err)
	}
	result := waitControlOutcome(t, a, user, controlProof(active))
	if result.Status != "taken_over" || result.Recovery != "restored" {
		t.Fatalf("%+v", result)
	}
	final, _ := a.SessionControl(user, "board")
	if !final.Writable || !final.AIPaused {
		t.Fatal("human not pinned", final)
	}
	if !strings.HasSuffix(string(fake.writtenData()), string([]byte{3})) {
		t.Fatal("missing bounded recovery interrupt")
	}
}

func TestTakeoverAfterCompletedManagedCommandKeepsSessionOpen(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "CL-human", "user")
	agent := controlTestCommandAgent(t, a)
	terminal, _ := a.session("board")
	fake := terminal.(*fakeConnectedSession)
	fake.onWrite = func(q session.WriteRequest) {
		fake.mu.Lock()
		event := fake.events[len(fake.events)-1]
		fake.mu.Unlock()
		token := strings.TrimPrefix(event.Metadata["command_id"].(string), "CMD-")
		fake.emitOutput([]byte("\x1e\x1f" + token + "\x1f\x1e" + "1.0\n" + "\x1d\x1c" + token + ":0\x1c\x1d"))
	}
	initial, _ := a.SessionControlProof(agent, "board")
	if _, err := a.ExecuteTerminalCommand(WithControlProof(agent, initial), "board", "uname -r"); err != nil {
		t.Fatal(err)
	}
	idle, _ := a.SessionControl(user, "board")
	if idle.State != "idle" {
		t.Fatal("expected idle Session", idle)
	}
	if _, err := a.TakeControl(user, "board", controlProof(idle)); err != nil {
		t.Fatal(err)
	}
	if result := waitControlOutcome(t, a, user, controlProof(idle)); result.Recovery != "restored" {
		t.Fatalf("completed command closed Session: %+v", result)
	}
}

func TestControlExpiryClosesEvenUntouchedScopeAndCannotRenew(t *testing.T) {
	a, _, _ := instanceFixture(t)
	agent := controlTestWriter(t, a, "board")
	v, _ := a.SessionControlProof(agent, "board")
	active, err := a.BeginControl(agent, "board", v)
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := a.manager.Reference("board")
	a.leases.mu.Lock()
	r := a.leases.controls.entries[ref]
	r.view.ExpiresAt = time.Now().Add(-time.Second)
	a.leases.mu.Unlock()
	a.expireControl(r, active.Version, active.OperationID)
	result := waitControlOutcome(t, a, agent, controlProof(active))
	if result.Reason != "control_expired" || result.Recovery != "session_closed" {
		t.Fatalf("%+v", result)
	}
	if _, err = a.RenewControl(agent, "board", controlProof(active)); !errors.Is(err, ErrSessionNotFound) {
		t.Fatal(err)
	}
}

func TestControlRejectsEndedPresenceAndConcurrentTakeover(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "CL-user", "user")
	expired := controlTestClient(t, a, "CL-user", "user")
	p := expired.Value(instanceProofKey{}).(InstanceProof)
	if err := a.EndClientInstance(expired, p); err != nil {
		t.Fatal(err)
	}
	v, _ := a.SessionControl(user, "board")
	if _, err := a.WriteSession(WithControlProof(expired, controlProof(v)), "board", session.WriteRequest{Actor: "user", Data: []byte("stale")}); !errors.Is(err, ErrClientInstance) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan ControlResult, 16)
	for range 16 {
		wg.Go(func() {
			r, err := a.TakeControl(user, "board", controlProof(v))
			if err != nil {
				t.Error(err)
			}
			results <- r
		})
	}
	wg.Wait()
	close(results)
	for r := range results {
		if r.Version != v.Version {
			t.Fatal("duplicate targeted another generation")
		}
	}
	final := waitControlOutcome(t, a, user, controlProof(v))
	if final.Status != "taken_over" {
		t.Fatal(final)
	}
}

func TestControlReleaseFailureDoesNotLeaveAutomaticScope(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "CL-user", "user")
	v, _ := a.SessionControl(user, "board")
	if _, err := a.WriteSession(WithControlProof(user, controlProof(v)), "board", session.WriteRequest{Actor: "user", Data: []byte("unfinished")}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AcquireLease(WithControlProof(user, controlProof(v)), "board", "test-owner", LeaseTypeFileTransfer); !errors.Is(err, ErrTerminalCommandInputPending) {
		t.Fatal(err)
	}
	next, _ := a.SessionControl(user, "board")
	if next.State != "idle" || next.Version == v.Version {
		t.Fatal("failed admission retained automatic scope", next)
	}
}

func TestControlStaleManagementCannotCloseSuccessor(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "CL-user", "user")
	v, _ := a.SessionControl(user, "board")
	if _, err := a.TakeControl(user, "board", controlProof(v)); err != nil {
		t.Fatal(err)
	}
	_ = waitControlOutcome(t, a, user, controlProof(v))
	if _, err := a.CloseSession(WithControlProof(user, controlProof(v)), "board"); !errors.Is(err, ErrControlStale) {
		t.Fatal(err)
	}
	current, err := a.SessionControl(user, "board")
	if err != nil || !current.Writable {
		t.Fatal("stale close affected takeover", current, err)
	}
}

func TestCloseSessionRequiresManagementAndCurrentControl(t *testing.T) {
	a, agent, _ := instanceFixture(t)
	human := WithClientIdentity(t.Context(), session.ClientIdentity{ID: "CL-user", Kind: "user"})
	for _, ctx := range []context.Context{
		t.Context(), WithStdioObserver(t.Context()), WithClientAccess(agent, ClientAccess{Write: true}),
		WithClientAccess(human, ClientAccess{Manage: true}),
	} {
		if _, err := a.CloseSession(ctx, "board"); err == nil {
			t.Fatal("closed a Session without management authority and control")
		}
	}
	if _, err := a.CloseSession(WithLocalOperator(t.Context()), "board"); err != nil {
		t.Fatalf("local operator could not close original registration: %v", err)
	}
}

func TestControlDelegatedExecutorReturnsHumanOwnershipToParent(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "CL-user", "user")
	initial, _ := a.SessionControl(user, "board")
	_, err := a.TakeControl(user, "board", controlProof(initial))
	if err != nil {
		t.Fatal(err)
	}
	_ = waitControlOutcome(t, a, user, controlProof(initial))
	parentProof := user.Value(instanceProofKey{}).(InstanceProof)
	use, err := a.SetClientUse(user, parentProof, "file", "board", "operation")
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := a.DelegateClientInstance(user, parentProof, use.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, childProof, err := a.RegisterClientInstance(user, InstanceRegistration{Name: "child", Entry: "cli", Delegation: ticket})
	if err != nil {
		t.Fatal(err)
	}
	child, err := a.BindClientInstance(WithInstanceProof(user, childProof), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	current, _ := a.SessionControlProof(child, "board")
	if current.Version == "" {
		t.Fatal("validated child cannot execute parent intent")
	}
	lease, err := a.AcquireLease(WithControlProof(child, current), "board", "child-owner", LeaseTypeTerminal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.WriteSessionWithLease(WithControlProof(child, lease.Control), "board", lease.Owner, session.WriteRequest{Actor: "user", Data: []byte("child\n")}); err != nil {
		t.Fatal(err)
	}
	if err = a.ReleaseLease(WithControlProof(child, lease.Control), "board", lease.Owner); err != nil {
		t.Fatal(err)
	}
	final, _ := a.SessionControl(user, "board")
	if !final.Writable || final.Client.InstanceID != ClientIdentityFromContext(user).InstanceID {
		t.Fatal("child stole parent ownership", final)
	}
	other, _ := a.SessionControl(user, "other")
	if _, err = a.WriteSession(WithControlProof(child, controlProof(other)), "other", session.WriteRequest{Actor: "user", Data: []byte("escape")}); !errors.Is(err, ErrSessionNotFound) {
		t.Fatal("delegate crossed target", err)
	}
	if _, err = a.AllowAI(child, "other", controlProof(other)); !errors.Is(err, ErrSessionNotFound) {
		t.Fatal("delegate resumed another target", err)
	}
	status, err := a.AllowAI(child, "board", controlProof(final))
	if err != nil || status.AIPaused {
		t.Fatal("valid delegate could not resume its parent target", err)
	}
	takeover := controlProof(status)
	if _, err := a.TakeControl(child, "board", takeover); err != nil {
		t.Fatal("delegate could not take control of its target", err)
	}
	if got := waitControlOutcome(t, a, child, takeover); got.RequestedBy.InstanceID != childProof.ID {
		t.Fatal("delegate could not retrieve its own takeover receipt", got)
	}
}

func TestControlPrivateDebugRecoveryCannotWriteThroughReplacementLease(t *testing.T) {
	a, _, _ := instanceFixture(t)
	agent := controlTestClient(t, a, "CL-agent", "agent")
	v, _ := a.SessionControl(WithLocalOperator(t.Context()), "board")
	terminal, ref, _ := a.manager.GetWithReference("board")
	lease, err := a.acquireSessionLease(WithControlProof(agent, controlProof(v)), terminal, ref, "debug-owner", LeaseTypeDebug, nil)
	if err != nil {
		t.Fatal(err)
	}
	run := &debugRun{app: a, terminal: terminal, reference: lease.sessionReference, owner: lease.Owner}
	a.leases.mu.Lock()
	r := a.leases.controls.entries[lease.sessionReference]
	a.stopControlLocked(r, session.ClientIdentity{}, "control_expired")
	a.leases.mu.Unlock()
	if n, err := run.write(context.Background(), []byte("stale")); n != 0 || !errors.Is(err, ErrControlStale) {
		t.Fatal(n, err)
	}
	run.controlRecovery = true
	if n, err := run.write(context.Background(), []byte("recovery")); n != len("recovery") || err != nil {
		t.Fatal(n, err)
	}
	if err = a.releaseTaskLease(terminal, ref, lease.Owner); err != nil {
		t.Fatal(err)
	}
	if n, err := run.write(context.Background(), []byte("late")); n != 0 || !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatal("recovery survived owner release", n, err)
	}
}
