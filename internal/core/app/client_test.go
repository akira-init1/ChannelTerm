package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// Model a read that already copied bytes when the endpoint policy changed.
type bufferedPolicyRead struct {
	*fakeConnectedSession
	started chan struct{}
	release chan struct{}
}

func (s bufferedPolicyRead) ReadOutput(ctx context.Context, _ session.OutputCursor, _ int) (session.OutputChunk, error) {
	close(s.started)
	<-ctx.Done()
	<-s.release
	return session.OutputChunk{Data: []byte("private"), Next: 7}, nil
}

func TestReadDiscardsBufferedBytesWhenEndpointBecomesManual(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	terminal := bufferedPolicyRead{newFakeConnectedSession("board"), make(chan struct{}), make(chan struct{})}
	if err := terminal.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "fixture-a"}); err != nil {
		t.Fatal(err)
	}
	a, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	agent := WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: "reader", Kind: "agent"}), ClientAccess{})
	agent = grantFixtureRead(t, a, agent, "board")
	ctx, stop := context.WithTimeout(agent, 3*time.Second)
	defer stop()
	type outcome struct {
		chunk session.OutputChunk
		err   error
	}
	done := make(chan outcome, 1)
	go func() {
		var cursor session.OutputCursor
		chunk, err := a.ReadSession(ctx, "board", &cursor, 100)
		done <- outcome{chunk, err}
	}()
	select {
	case <-terminal.started:
	case <-ctx.Done():
		t.Fatal("read did not start")
	}
	a.applyConnectionPolicy(a.connectionFor("board"), true)
	a.applyConnectionPolicy(a.connectionFor("board"), false)
	close(terminal.release)
	result := <-done
	if !errors.Is(result.err, ErrManualOnly) || len(result.chunk.Data) != 0 || result.chunk.Next != 0 {
		t.Fatalf("revoked read returned %+v, %v", result.chunk, result.err)
	}
}

func TestManualRevocationSurvivesEarlierRequestCancellation(t *testing.T) {
	a, _, _ := instanceFixture(t)
	parent, stop := context.WithCancel(WithStdioObserver(t.Context()))
	ctx, finish, err := a.GuardSessionCall(parent, "board")
	if err != nil {
		t.Fatal(err)
	}
	key := a.connectionFor("board")
	_, finishRead, err := a.guardConnection(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	stop()
	a.applyConnectionPolicy(key, true)
	a.applyConnectionPolicy(key, false)
	if err := finishRead(); !errors.Is(err, ErrManualOnly) {
		t.Fatal("nested read retained data", err)
	}
	if err := finish(); !errors.Is(err, ErrManualOnly) {
		t.Fatal("request retained data", err)
	}
}

func TestDetachedWorkerRetainsGuardAfterRequestFinishes(t *testing.T) {
	a, _, _ := instanceFixture(t)
	agent := WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: "worker", Kind: "agent"}), ClientAccess{Write: true})
	request, finishRequest, err := a.GuardSessionCall(agent, "board")
	if err != nil {
		t.Fatal(err)
	}
	key := a.connectionFor("board")
	worker, finishWorker, err := a.guardConnection(context.WithoutCancel(request), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := finishRequest(); err != nil {
		t.Fatal(err)
	}
	if worker.Err() != nil {
		t.Fatal("request exit stopped independent work")
	}
	a.applyConnectionPolicy(key, true)
	a.applyConnectionPolicy(key, false)
	if !errors.Is(context.Cause(worker), ErrManualOnly) {
		t.Fatal("detached worker missed endpoint revocation", context.Cause(worker))
	}
	if err := finishWorker(); !errors.Is(err, ErrManualOnly) {
		t.Fatal("detached worker published a revoked result", err)
	}
}

func TestTerminalHistoryChecksPrincipalAndManualPolicyAtApplication(t *testing.T) {
	a, _, _ := instanceFixture(t)
	agent := WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: "reader", Kind: "agent"}), ClientAccess{})
	agent = grantFixtureRead(t, a, agent, "board")
	reads := map[string]func(context.Context, string) error{
		"attach": func(ctx context.Context, id string) error { _, _, err := a.AttachSession(ctx, id); return err },
		"detach": func(ctx context.Context, id string) error { _, _, err := a.DetachSession(ctx, id); return err },
		"output": func(ctx context.Context, id string) error { _, err := a.ReadSession(ctx, id, nil, 1); return err },
		"activity": func(ctx context.Context, id string) error {
			_, err := a.ReadSessionActivity(ctx, id, nil, 1)
			return err
		},
		"events": func(ctx context.Context, id string) error { _, err := a.ReadSessionEvents(ctx, id, nil, 1); return err },
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			for _, id := range []string{"board", "absent"} {
				if err := read(t.Context(), id); !errors.Is(err, ErrControlRequired) {
					t.Fatalf("anonymous read %q returned %v", id, err)
				}
			}
			if err := read(agent, "board"); err != nil {
				t.Fatal(err)
			}
			key := a.connectionFor("board")
			a.applyConnectionPolicy(key, true)
			defer a.applyConnectionPolicy(key, false)
			if err := read(agent, "board"); !errors.Is(err, ErrManualOnly) {
				t.Fatal("protected read", err)
			}
			if err := read(WithStdioObserver(t.Context()), "board"); !errors.Is(err, ErrManualOnly) {
				t.Fatal("stdio observed protected data", err)
			}
			if err := read(WithLocalOperator(t.Context()), "board"); err != nil {
				t.Fatal("operator read", err)
			}
		})
	}
}

func TestAttachmentEventsDeriveActorFromAdmittedCaller(t *testing.T) {
	a, agent, _ := instanceFixture(t)
	agent = grantFixtureRead(t, a, agent, "board")
	operator := WithLocalOperator(t.Context())
	for _, tc := range []struct {
		ctx   context.Context
		actor string
	}{
		{WithClientAccess(agent, ClientAccess{}), "agent"},
		{operator, "user"},
		{WithStdioObserver(t.Context()), "unknown"},
	} {
		if _, _, err := a.AttachSession(tc.ctx, "board"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := a.DetachSession(tc.ctx, "board"); err != nil {
			t.Fatal(err)
		}
		events, err := a.ReadSessionEvents(operator, "board", nil, 2)
		if err != nil || len(events.Events) != 2 {
			t.Fatalf("read attachment events: %+v, %v", events, err)
		}
		for i, kind := range []session.EventType{session.EventSessionAttached, session.EventSessionDetached} {
			event := events.Events[i]
			if event.Type != kind || event.Actor != tc.actor || event.Client != ClientIdentityFromContext(tc.ctx) {
				t.Fatalf("unexpected event for %s: %+v", tc.actor, event)
			}
		}
	}
	before, err := a.ReadSessionEvents(operator, "board", nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.DetachSession(t.Context(), "board"); !errors.Is(err, ErrControlRequired) {
		t.Fatal("undeclared caller", err)
	}
	after, err := a.ReadSessionEvents(operator, "board", nil, 1)
	if err != nil || before.Next != after.Next {
		t.Fatal("denied detachment changed event history", after, err)
	}
}

func TestTerminalObservationRequiresCurrentInstanceAtAdmission(t *testing.T) {
	a, agent, now := instanceFixture(t)
	agent = grantFixtureRead(t, a, WithClientAccess(agent, ClientAccess{}), "board")
	_, proof := registerInstance(t, a, agent)
	bind := func(base context.Context, p InstanceProof) context.Context {
		t.Helper()
		bound, err := a.BindClientInstance(WithInstanceProof(base, p), "mcp")
		if err != nil {
			t.Fatal(err)
		}
		return bound
	}
	bound := bind(agent, proof)
	check := func(ctx context.Context, want error) {
		t.Helper()
		_, raw := a.ReadSession(ctx, "board", nil, 1)
		_, activity := a.ReadSessionActivity(ctx, "board", nil, 1)
		_, events := a.ReadSessionEvents(ctx, "board", nil, 1)
		_, _, attach := a.AttachSession(ctx, "board")
		_, _, detach := a.DetachSession(ctx, "board")
		for _, err := range []error{raw, activity, events, attach, detach} {
			if !errors.Is(err, want) {
				t.Fatalf("observer admission = %v, want %v", err, want)
			}
		}
	}
	check(bound, nil)
	check(WithCredentialGeneration(bound, "rotated"), ErrClientInstance)
	use, err := a.SetClientUse(agent, proof, "fixture", "board", "operation")
	if err != nil {
		t.Fatal(err)
	}
	scopedProof := proof
	scopedProof.UseID = use.ID
	scoped := bind(agent, scopedProof)
	check(scoped, nil)
	if err := a.EndClientUse(agent, proof, use.ID); err != nil {
		t.Fatal(err)
	}
	check(scoped, ErrClientInstance)
	check(bound, nil)
	if err := a.EndClientInstance(agent, proof); err != nil {
		t.Fatal(err)
	}
	check(bound, ErrClientInstance)
	stdio := WithStdioObserver(t.Context())
	_, observer := registerInstance(t, a, stdio)
	declared := bind(stdio, observer)
	check(declared, nil)
	*now = now.Add(ClientInstanceTTL)
	check(declared, ErrClientInstance)
}

func TestGuardedReadRejectsReplacementWithSameID(t *testing.T) {
	a, _, _ := instanceFixture(t)
	ctx, finish, err := a.GuardSessionCall(WithStdioObserver(t.Context()), "board")
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	old, ok := a.manager.Remove("board")
	if !ok {
		t.Fatal("original registration missing")
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	next := newFakeConnectedSession("board")
	if err := next.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.Register(next); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ReadSessionEvents(ctx, "board", nil, 8); !errors.Is(err, ErrSessionNotFound) {
		t.Fatal("original read crossed registrations", err)
	}
	for _, publish := range []func(context.Context, string) (string, string, error){a.AttachSession, a.DetachSession} {
		if _, _, err := publish(ctx, "board"); !errors.Is(err, ErrSessionNotFound) {
			t.Fatal("attachment event crossed registrations", err)
		}
	}
	if _, err := a.ReadSessionEvents(WithStdioObserver(t.Context()), "board", nil, 8); err != nil {
		t.Fatal("fresh read rejected", err)
	}
}

func TestGuardedOperationCannotChangeRegistration(t *testing.T) {
	a, _, _ := instanceFixture(t)
	ctx, finish, err := a.GuardSessionCall(WithLocalOperator(t.Context()), "board")
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	old, ok := a.manager.Remove("board")
	if !ok {
		t.Fatal("missing original Session")
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	next := newFakeConnectedSession("board")
	if err := next.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.Register(next); err != nil {
		t.Fatal(err)
	}
	if _, stop, err := a.GuardSessionCall(ctx, "board"); !errors.Is(err, ErrSessionNotFound) {
		if stop != nil {
			stop()
		}
		t.Error("nested dispatch replaced the original target", err)
	}
	if n, err := a.WriteSession(ctx, "board", session.WriteRequest{Actor: session.ActorUser, Data: []byte("fixture")}); n != 0 || !errors.Is(err, ErrSessionNotFound) {
		t.Error("write reached the replacement registration", n, err)
	}
	if _, terminal, _, err := a.operationTarget(ctx, "other"); terminal != nil || !errors.Is(err, ErrSessionNotFound) {
		t.Error("worker switched to a different device", err)
	}
	if _, err := a.SessionControl(ctx, "board"); !errors.Is(err, ErrSessionNotFound) {
		t.Error("old request read successor control", err)
	}
	if _, err := a.CloseSession(ctx, "board"); !errors.Is(err, ErrSessionNotFound) {
		t.Error("old request closed successor", err)
	}
}

func TestClientProvenanceRetainedDuringDetachedLeaseCleanup(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	terminal := newFakeConnectedSession("board")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatal(err)
	}
	application, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	ctx := controlTestWriter(t, application, "board")
	client := ClientIdentityFromContext(ctx)
	idle, err := application.SessionControl(ctx, "board")
	if err != nil {
		t.Fatal(err)
	}
	ctx = WithControlProof(ctx, controlProof(idle))
	lease, err := application.AcquireLease(ctx, "board", "example-owner", LeaseTypeTerminal)
	if err != nil {
		t.Fatal(err)
	}
	if lease.Client != client {
		t.Fatal("lease lost source")
	}
	var observed session.WriteRequest
	terminal.onWrite = func(request session.WriteRequest) { observed = request }
	if _, err := application.WriteSessionWithLease(WithLocalOperator(context.Background()), "board", "example-owner", session.WriteRequest{Actor: session.ActorSystem, Data: []byte{3}}); err != nil {
		t.Fatal(err)
	}
	if observed.Client != client || observed.Actor != session.ActorSystem {
		t.Fatal("cleanup lost initiating client or system execution label")
	}
	if err := application.ReleaseLease(WithLocalOperator(t.Context()), "board", "example-owner"); err != nil {
		t.Fatal(err)
	}
	// A later unregistered request cannot inject a client identity in the payload.
	if _, err := application.WriteSession(WithLocalOperator(context.Background()), "board", session.WriteRequest{Client: client, Actor: session.ActorUser, Data: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	if observed.Client.ID != "" {
		t.Fatal("payload forged authentication")
	}
	events, err := application.ReadSessionEvents(WithLocalOperator(t.Context()), "board", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events.Events {
		if event.Type == session.EventLeaseAcquired || event.Type == session.EventLeaseReleased {
			if event.Client != client {
				t.Fatal("lease event lost identity")
			}
		}
	}
}

func TestClientOperationReferencePreservesEventsAndInputTracker(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	terminal := newFakeConnectedSession("board")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatal(err)
	}
	client := session.ClientIdentity{ID: "CL-example", Name: "AI", Kind: "agent"}
	ref := sessionForClient(terminal, client)
	if err := checkDebugPendingInput(ref); err != nil {
		t.Fatalf("changed empty input semantics: %v", err)
	}
	ref.PublishEvent(session.Event{Type: session.EventOperationState, Actor: "system", Metadata: map[string]any{"state": "recovering"}})
	events, err := terminal.ReadRecentEvents(10)
	if err != nil {
		t.Fatal(err)
	}
	if events.Events[len(events.Events)-1].Client != client {
		t.Fatal("asynchronous event lost initiating client")
	}
	if _, err := terminal.Write(session.WriteRequest{Actor: session.ActorUser, Data: []byte("unfinished")}); err != nil {
		t.Fatal(err)
	}
	if err := checkDebugPendingInput(ref); err == nil {
		t.Fatal("wrapper hid pending input")
	}
}
