package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/debugger"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestRetainedBridgeStatusRequiresOriginalCredentialAndEndpoint(t *testing.T) {
	a, s := bridgeFixture(t)
	origin := controlTestClient(t, a, "CL-origin", "agent")
	principal, ok := resultOwnerFromContext(origin)
	if !ok {
		t.Fatal("missing fixture principal")
	}
	ref, _ := a.manager.Reference(s.ID())
	key := a.connectionFor(ref)
	saved := BridgeStatus{BridgeID: "RSP-retained", SessionID: s.ID(), State: "failed", Error: "fixture failure"}
	a.bridges.runs = map[string]*bridgeRun{saved.BridgeID: {
		principal: principal, reference: ref, connection: key, terminal: s,
		request: BridgeStartRequest{Owner: bridgeTestOwner}, status: saved,
	}}
	defer func() { a.bridges.runs = nil }() // This retained fixture owns no worker.
	removed, _ := a.manager.Remove(ref)
	if err := removed.Close(); err != nil {
		t.Fatal(err)
	}
	next := newFakeConnectedSession(s.ID())
	if err := next.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.RegisterWithMetadata(next, session.SessionMetadata{Transport: "serial", Endpoint: "OTHER-FIXTURE"}); err != nil {
		t.Fatal(err)
	}
	ctx := WithClientAccess(origin, ClientAccess{})
	check := func(reader context.Context, want error) {
		t.Helper()
		got, err := a.RSPBridgeStatus(reader, saved.BridgeID, bridgeTestOwner)
		if want == nil {
			if err != nil || got != saved {
				t.Fatalf("retained status: %+v %v", got, err)
			}
		} else if !errors.Is(err, want) || got != (BridgeStatus{}) {
			t.Fatalf("denied status: %+v %v, want %v", got, err, want)
		}
	}
	check(ctx, nil)
	check(t.Context(), ErrControlRequired)
	check(WithStdioObserver(t.Context()), ErrClientPermissionDenied)
	check(WithCredentialGeneration(ctx, "rotated"), ErrClientPermissionDenied)
	check(controlTestClient(t, a, "other", "agent"), ErrClientPermissionDenied)
	check(WithInstanceProof(ctx, InstanceProof{}), ErrClientInstance)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	check(cancelled, context.Canceled)
	a.applyConnectionPolicy(key, true)
	check(ctx, ErrManualOnly)
	a.applyConnectionPolicy(key, false)
	check(ctx, nil)
	// Keep the snapshot busy while the original endpoint is revoked and allowed
	// again. A read admitted before revocation must discard its buffered status.
	run := a.bridges.runs[saved.BridgeID]
	run.mu.Lock()
	done := make(chan error, 1)
	go func() {
		got, err := a.RSPBridgeStatus(ctx, saved.BridgeID, bridgeTestOwner)
		if got != (BridgeStatus{}) {
			err = fmt.Errorf("revoked status returned: %+v", got)
		}
		done <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.access.mu.Lock()
		registered := len(a.access.calls) > 0
		a.access.mu.Unlock()
		if registered {
			break
		}
		if time.Now().After(deadline) {
			run.mu.Unlock()
			<-done
			t.Fatal("status read did not register with original endpoint")
		}
		time.Sleep(time.Millisecond)
	}
	a.applyConnectionPolicy(key, true)
	a.applyConnectionPolicy(key, false)
	run.mu.Unlock()
	if err := <-done; !errors.Is(err, ErrManualOnly) {
		t.Fatalf("in-flight status: %v", err)
	}
	if len(next.writtenData()) != 0 {
		t.Fatal("observation wrote to replacement")
	}
}

func TestRSPBridgeListFiltersAndSortsSnapshots(t *testing.T) {
	a, s := bridgeFixture(t)
	// These status-only records exercise ordering and all lifecycle states
	// without relying on IPv6 availability or binding fixed test ports.
	ref, _ := a.manager.Reference(s.ID())
	runs := map[string]*bridgeRun{}
	for i, state := range []string{"listening", "connected", "disconnected", "recovering", "closed", "failed", "restored"} {
		id := fmt.Sprintf("RSP-%d", i)
		runs[id] = &bridgeRun{reference: ref, status: BridgeStatus{BridgeID: id, SessionID: s.ID(), State: state, Address: fmt.Sprintf("[::1]:%d", 48003-i)}}
	}
	runs["RSP-extra"] = &bridgeRun{status: BridgeStatus{BridgeID: "RSP-extra", SessionID: "removed", State: "disconnected", Address: "127.0.0.1:48000"}}
	a.bridges.runs = runs
	defer func() { a.bridges.runs = nil }() // The records own no workers or endpoints.
	items, err := a.ListRSPBridges(WithLocalOperator(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, item := range items {
		ids = append(ids, item.BridgeID)
		if item.BridgeID == "RSP-extra" {
			if item.SessionID != "removed" || item.SessionRef != "" || item.Target != "" {
				t.Fatalf("removed Session metadata: %+v", item)
			}
		} else if item.SessionRef != "SER-1" || item.Target != "TEST-NO-HARDWARE" || item.Port < 48000 {
			t.Fatalf("incorrect Session/IPv6 metadata: %+v", item)
		}
	}
	if want := []string{"RSP-extra", "RSP-3", "RSP-2", "RSP-1", "RSP-0"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("bridge order = %v, want %v", ids, want)
	}
}

func TestRSPBridgeListObservesWithoutRenewingOrDisclosingSecrets(t *testing.T) {
	a, s := bridgeFixture(t)
	items, err := a.ListRSPBridges(WithLocalOperator(t.Context()))
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("empty inventory = %+v, %v", items, err)
	}
	start, err := a.StartRSPBridge(WithLocalOperator(t.Context()), bridgeRequest())
	if err != nil {
		t.Fatal(err)
	}
	r := a.bridges.runs[start.Status.BridgeID]
	lease, _, err := a.LeaseStatus(s.ID())
	if err != nil {
		t.Fatal(err)
	}
	assertListed := func(state string) {
		t.Helper()
		items, err := a.ListRSPBridges(WithLocalOperator(t.Context()))
		if err != nil || len(items) != 1 {
			t.Fatalf("inventory = %+v, %v", items, err)
		}
		item := items[0]
		if item.State != state || item.BridgeID != start.Status.BridgeID || item.SessionID != s.ID() || item.Address != start.Connection.Address || item.Port != netip.MustParseAddrPort(start.Connection.Address).Port() {
			t.Fatalf("incorrect snapshot: %+v", item)
		}
		if !item.ExpiresAt.Equal(start.Status.ExpiresAt) {
			t.Fatal("inventory renewed management heartbeat")
		}
		encoded, err := json.Marshal(items)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{bridgeTestOwner, r.owner, start.Connection.Token, start.Connection.Fingerprint} {
			if strings.Contains(string(encoded), secret) {
				t.Fatal("inventory disclosed a credential")
			}
		}
	}
	assertListed("listening")
	ctx, cancel := context.WithCancel(WithLocalOperator(t.Context()))
	cancel()
	if _, err := a.ListRSPBridges(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled inventory: %v", err)
	}
	client, err := debugger.DialBridge(context.Background(), *start.Connection)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	waitBridgeState(t, a, start.Status.BridgeID, "connected")
	assertListed("connected")
	client.Close()
	waitBridgeState(t, a, start.Status.BridgeID, "disconnected")
	assertListed("disconnected")
	after, active, err := a.LeaseStatus(s.ID())
	if err != nil || !active || !after.ExpiresAt.Equal(lease.ExpiresAt) || len(s.writtenData()) != 0 {
		t.Fatalf("observation changed lease or target input: %+v, %v", after, err)
	}
	if _, err := a.CloseRSPBridge(WithLocalOperator(t.Context()), start.Status.BridgeID, bridgeTestOwner); err != nil {
		t.Fatal(err)
	}
	items, err = a.ListRSPBridges(WithLocalOperator(t.Context()))
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("closed bridge retained in inventory: %+v, %v", items, err)
	}
}

func TestDebugInventoriesRequireHostReadAndKeepOriginalBridgeRegistration(t *testing.T) {
	a, original := bridgeFixture(t)
	ref, _ := a.manager.Reference(original.ID())
	a.bridges.runs = map[string]*bridgeRun{"RSP-fixture": {reference: ref, status: BridgeStatus{
		BridgeID: "RSP-fixture", SessionID: original.ID(), State: "disconnected", Address: "127.0.0.1:43001",
	}}}
	defer func() { a.bridges.runs = nil }()
	if _, ok := a.manager.RemoveRegistration(original.ID(), ref); !ok {
		t.Fatal("remove original")
	}
	defer original.Close()
	if err := a.manager.RegisterWithMetadata(newFakeConnectedSession(original.ID()), session.SessionMetadata{Transport: "serial", Endpoint: "replacement"}); err != nil {
		t.Fatal(err)
	}
	reader := WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: "fixture", Kind: "agent"}), ClientAccess{})
	child := WithClientIdentity(reader, session.ClientIdentity{ID: "fixture", Kind: "agent", InstanceID: "child", ParentInstanceID: "parent"})
	for _, ctx := range []context.Context{t.Context(), child, WithInstanceProof(reader, InstanceProof{ID: "expired"})} {
		if rows, err := a.ListRSPBridges(ctx); err == nil || len(rows) != 0 {
			t.Fatalf("unauthorized bridge rows=%v err=%v", rows, err)
		}
		if rows, err := a.DebugOverview(ctx); err == nil || len(rows.Operations) != 0 {
			t.Fatalf("unauthorized overview=%v err=%v", rows, err)
		}
		if status, err := a.HostIdlePolicy(ctx); err == nil || len(status.Sessions) != 0 {
			t.Fatalf("unauthorized idle inventory=%v err=%v", status, err)
		}
	}
	bridges, err := a.ListRSPBridges(reader)
	if err != nil || len(bridges) != 1 || bridges[0].Target != "" || bridges[0].SessionRef != "" {
		t.Fatalf("bridge exposed replacement: %v err=%v", bridges, err)
	}
	overview, err := a.DebugOverview(reader)
	if err != nil || len(overview.Operations) != 1 {
		t.Fatalf("overview=%v err=%v", overview, err)
	}
	port := overview.Operations[0].Ports[0]
	if port.Address != bridges[0].Address || port.Port != bridges[0].Port || port.State != "observed" {
		t.Fatalf("inconsistent Host endpoint: %v / %v", port, bridges[0])
	}
}

func TestRSPBridgeListConcurrentStartAndClose(t *testing.T) {
	a, _ := bridgeFixture(t)
	ctx, cancel := context.WithCancel(WithLocalOperator(t.Context()))
	done := make(chan error, 1)
	go func() {
		for {
			if _, err := a.ListRSPBridges(ctx); err != nil {
				done <- err
				return
			}
		}
	}()
	defer func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("concurrent inventory: %v", err)
		}
	}()
	for i := range 8 {
		s := newFakeConnectedSession(fmt.Sprintf("board-%d", i))
		if err := s.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := a.manager.RegisterWithMetadata(s, session.SessionMetadata{Transport: "serial", Endpoint: "TEST-NO-HARDWARE"}); err != nil {
			t.Fatal(err)
		}
		q := bridgeRequest()
		q.SessionID, q.RequestID = s.ID(), s.ID()
		start, err := a.StartRSPBridge(WithLocalOperator(t.Context()), q)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.CloseRSPBridge(WithLocalOperator(t.Context()), start.Status.BridgeID, bridgeTestOwner); err != nil {
			t.Fatal(err)
		}
	}
}
