package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestAgentActivityUsesAndBoundedHistory(t *testing.T) {
	tracker := NewAgentActivityTracker()
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tracker.clock = func() time.Time { return clock }
	ctx := WithAgentActivityTracker(t.Context(), tracker)
	agent := func(id string) context.Context {
		return WithClientIdentity(ctx, session.ClientIdentity{ID: id, Name: "Same Name", Kind: "agent"})
	}
	open, stop := BeginAgentActivity(agent("one"), "terminal_wait")
	ObserveAgentSession(open, "shared")
	var group sync.WaitGroup
	for _, id := range []string{"one", "two"} {
		group.Go(func() {
			call, finish := BeginAgentActivity(agent(id), "terminal_read")
			ObserveAgentSession(call, "shared")
			finish(AgentCallCompleted)
			finish(AgentCallFailed)
		})
	}
	group.Wait()
	page := tracker.Snapshot(AgentActivityQuery{SessionID: "shared", Limit: 1})
	if len(page.Running) != 1 || len(page.Recent) != 1 || len(page.Uses) != 1 || page.UsesNext == "" || page.RecentNext == "" {
		t.Fatalf("unexpected page: %+v", page)
	}
	page2 := tracker.Snapshot(AgentActivityQuery{SessionID: "shared", Limit: 1, UsesBefore: page.UsesNext, RecentBefore: page.RecentNext})
	if len(page2.Uses) != 1 || page2.Uses[0] == page.Uses[0] || len(page2.Recent) != 1 || page2.Recent[0].CallID == page.Recent[0].CallID || page2.Recent[0].Status != AgentCallCompleted {
		t.Fatalf("unexpected following page: %+v", page2)
	}
	for i := range agentActivityRelationLimit {
		clock = clock.Add(time.Second)
		call, finish := BeginAgentActivity(agent("one"), "terminal_read")
		ObserveAgentSession(call, fmt.Sprintf("session-%d", i))
		finish(AgentCallCompleted)
	}
	if len(tracker.uses) != agentActivityRelationLimit || len(tracker.history) != agentActivityHistoryLimit {
		t.Fatal("retained storage exceeded its limits")
	}
	snapshot := tracker.Snapshot(AgentActivityQuery{AgentID: "one", Status: AgentCallRunning})
	if len(snapshot.Running) != 1 || len(snapshot.Recent) != 0 || snapshot.Running[0].DurationMS == 0 {
		t.Fatalf("running call was evicted or duration lost: %+v", snapshot)
	}
	clock = clock.Add(agentActivityRelationTTL)
	tracker.Snapshot(AgentActivityQuery{})
	if len(tracker.uses) != 0 {
		t.Fatal("expired relationships were retained")
	}
	stop(AgentCallTimeout)
	last := tracker.Snapshot(AgentActivityQuery{SessionID: "shared"})
	if len(last.Running) != 0 || len(last.Recent) != 1 || last.Recent[0].Status != AgentCallTimeout || len(last.Uses) != 1 {
		t.Fatalf("ending the active call did not update its original relationship: %+v", last)
	}
}

func TestAgentActivityKeepsSavedChannelAcrossSessionIDReuse(t *testing.T) {
	a, base, _ := instanceFixture(t)
	tracker := NewAgentActivityTracker()
	ctx := WithAgentActivityTracker(base, tracker)
	const id = "board"
	ref, _ := a.manager.Reference(id)
	observe := func(reference string) func(AgentCallStatus) {
		call, finish := BeginAgentActivity(ctx, "terminal_read")
		a.observeAgentRegistration(call, id, reference)
		return finish
	}
	observe(ref)(AgentCallCompleted)
	const first = "CH-00000000000000000000000000000001"
	const second = "CH-00000000000000000000000000000002"
	generation, _ := a.manager.RegistrationIdentity(id, ref)
	if err := a.manager.BindResource(id, generation, first, nil); err != nil {
		t.Fatal(err)
	}
	finishOriginal := observe(ref)
	original, ok := a.manager.Remove(id)
	if !ok {
		t.Fatal("missing original Session")
	}
	defer original.Close()
	next := newFakeConnectedSession(id)
	if err := next.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.Register(next); err != nil {
		t.Fatal(err)
	}
	newRef, _ := a.manager.Reference(id)
	generation, _ = a.manager.RegistrationIdentity(id, newRef)
	if err := a.manager.BindResource(id, generation, second, nil); err != nil {
		t.Fatal(err)
	}
	observe(newRef)(AgentCallCompleted)
	observe(ref)(AgentCallCompleted)
	finishOriginal(AgentCallCompleted)
	for _, channel := range []string{first, second} {
		page := tracker.Snapshot(AgentActivityQuery{ChannelID: channel, SessionID: id})
		if len(page.Recent) != 1 || len(page.Uses) != 1 || page.Recent[0].ChannelID != channel {
			t.Fatalf("wrong original association for %q: %+v", channel, page)
		}
	}
	if page := tracker.Snapshot(AgentActivityQuery{ChannelID: id}); len(page.Recent)+len(page.Uses) != 0 {
		t.Fatal("Session ID matched a saved Channel filter")
	}
	all := tracker.Snapshot(AgentActivityQuery{SessionID: id})
	if len(all.Uses) != 3 || len(all.Recent) != 4 {
		t.Fatalf("unbound or distinct saved associations lost: %+v", all)
	}
}

func TestAgentActivityProjectsManagedTransferProgress(t *testing.T) {
	tracker := NewAgentActivityTracker()
	ctx := WithAgentActivityTracker(t.Context(), tracker)
	ctx = WithClientIdentity(ctx, session.ClientIdentity{ID: "test-agent", Name: "Test", Kind: "agent"})
	call, finish := BeginAgentActivity(ctx, "file_transfer")
	ObserveAgentTransfer(call, TransferStatus{ID: "FT-private-key", State: "running", TotalBytes: 50})
	finish(AgentCallCompleted)
	latest := tracker.Snapshot(AgentActivityQuery{})
	latest.AddTransferProgress([]TransferSummary{{ID: "FT-private-key", Client: session.ClientIdentity{ID: "different"}, Bytes: 99, State: "failed"}})
	if latest.Recent[0].Progress.Bytes != 0 {
		t.Fatal("wrong caller's progress was included")
	}
	latest.AddTransferProgress([]TransferSummary{{ID: "FT-private-key", Client: ClientIdentityFromContext(ctx), Bytes: 45, TotalBytes: 50, State: "running"}})
	row := latest.Recent[0]
	if row.SessionID != "" || row.Status != AgentCallCompleted || row.Progress.Bytes != 45 || row.Progress.JobState != "running" {
		t.Fatalf("unexpected call and job status: %+v", row)
	}
	b, err := json.Marshal(latest)
	if err != nil || strings.Contains(string(b), "FT-private-key") {
		t.Fatalf("transfer linkage leaked: %s (%v)", b, err)
	}
}
