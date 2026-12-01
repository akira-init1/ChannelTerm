package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/debugger"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestRSPBridgeReportsDoNotControlRelay(t *testing.T) {
	a, s := bridgeFixture(t)
	start, err := a.StartRSPBridge(WithLocalOperator(t.Context()), bridgeRequest())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := debugger.DialBridge(context.Background(), *start.Connection)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	before := waitBridgeState(t, a, start.Status.BridgeID, "connected")
	q := BridgeReportRequest{BridgeID: before.BridgeID, Owner: bridgeTestOwner, Sequence: 1, Kind: "command", Text: "break main"}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := a.ReportRSPBridge(WithLocalOperator(t.Context()), q); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	for _, change := range []func(*BridgeReportRequest){
		func(q *BridgeReportRequest) { q.Owner = "wrong" },
		func(q *BridgeReportRequest) { q.Sequence = 0 },
		func(q *BridgeReportRequest) { q.Sequence = 1 << 53 },
		func(q *BridgeReportRequest) { q.Text = "different retry" },
		func(q *BridgeReportRequest) { q.Sequence = 2; q.Text = strings.Repeat("x", 4097) },
		func(q *BridgeReportRequest) { q.Sequence = 2; q.Text = "\xff" },
		func(q *BridgeReportRequest) { q.Sequence = 2; q.Text = " \n " },
		func(q *BridgeReportRequest) { q.Sequence = 2; q.Kind = "rsp" },
		func(q *BridgeReportRequest) { q.Sequence = 2; q.Text = "token=" + start.Connection.Token },
		func(q *BridgeReportRequest) { q.Sequence = 2; q.Text = "owner=" + bridgeTestOwner },
		func(q *BridgeReportRequest) { q.Sequence = 2; q.Text = a.bridges.runs[q.BridgeID].owner },
	} {
		bad := q
		change(&bad)
		if _, err := a.ReportRSPBridge(WithLocalOperator(t.Context()), bad); err == nil {
			t.Fatal("invalid report accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.ReportRSPBridge(ctx, q); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled report: %v", err)
	}
	q.Sequence, q.Kind, q.Text = 3, "state", "shell_verified (caller claim only)"
	if _, err := a.ReportRSPBridge(WithLocalOperator(t.Context()), q); err != nil {
		t.Fatal(err)
	}
	q.Sequence = 1
	if _, err := a.ReportRSPBridge(WithLocalOperator(t.Context()), q); err == nil {
		t.Fatal("old report accepted")
	}
	after, _ := a.RSPBridgeStatus(WithLocalOperator(t.Context()), before.BridgeID, bridgeTestOwner)
	if before != after || len(s.writtenData()) != 0 {
		t.Fatalf("report changed bridge/TTY: before=%+v after=%+v", before, after)
	}
	output, _ := s.ReadRecent(4096)
	if len(output.Data) != 0 {
		t.Fatal("report entered shell output")
	}
	for range 2 { // Independent readers see the same retained reports.
		chunk, _ := s.ReadEvents(context.Background(), 0, 100)
		var reports []session.Event
		for _, event := range chunk.Events {
			if event.Type == session.EventDebugClientReport {
				reports = append(reports, event)
			}
		}
		if len(reports) != 2 || reports[0].Metadata["text"] != "break main" || reports[1].Metadata["sequence"] != uint64(3) || reports[0].Metadata["complete_audit"] != false || reports[0].Metadata["reported_by"] != "codex" {
			t.Fatalf("unexpected report history: %+v", reports)
		}
	}
	// Reporting errors and absence of observers leave both relay directions live.
	payload := []byte{0, 0xff, '$', '+', 3}
	conn.SetDeadline(time.Now().Add(time.Second))
	s.emitOutput(payload)
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("report failure affected target relay: %x %v", got, err)
	}
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for !bytes.Equal(s.writtenData(), payload) {
		if time.Now().After(deadline) {
			t.Fatal("report failure affected client relay")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := a.CloseRSPBridge(WithLocalOperator(t.Context()), before.BridgeID, bridgeTestOwner); err != nil {
		t.Fatal(err)
	}
	q.Sequence = 4
	if _, err := a.ReportRSPBridge(WithLocalOperator(t.Context()), q); err == nil {
		t.Fatal("new report on a closed bridge accepted")
	}
}

func TestBridgeReportRequiresCurrentWriterAfterWaiting(t *testing.T) {
	a, target := bridgeFixture(t)
	agent := controlTestWriter(t, a, target.ID())
	setFixtureBridgeGrant(t, a, agent, target.ID(), credentialGeneration(agent))
	idle, err := a.SessionControl(agent, target.ID())
	if err != nil {
		t.Fatal(err)
	}
	active, err := a.BeginControl(agent, target.ID(), controlProof(idle))
	if err != nil {
		t.Fatal(err)
	}
	writer := WithControlProof(agent, controlProof(active))
	start, err := a.StartRSPBridge(writer, bridgeRequest())
	if err != nil {
		t.Fatal(err)
	}
	report := BridgeReportRequest{BridgeID: start.Status.BridgeID, Owner: bridgeTestOwner, Sequence: 1, Kind: "state", Text: "fixture stopped"}
	check := func(ctx context.Context, want error) {
		t.Helper()
		result, err := a.ReportRSPBridge(ctx, report)
		if !errors.Is(err, want) || result != (BridgeReportResult{}) {
			t.Fatalf("denied report: %+v, %v; want %v", result, err, want)
		}
	}
	check(t.Context(), ErrControlRequired)
	check(WithClientAccess(writer, ClientAccess{}), ErrDevicePermissionDenied)
	check(WithCredentialGeneration(writer, "new-issuance"), ErrClientPermissionDenied)
	check(WithControlProof(agent, controlProof(idle)), ErrControlStale)
	check(WithControlProof(agent, ControlProof{Version: active.Version, OperationID: "other-operation"}), ErrControlStale)
	run := a.bridges.runs[report.BridgeID]
	run.op.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := a.ReportRSPBridge(writer, report)
		done <- err
	}()
	// Wait until the report is covered by the endpoint policy before revoking
	// and re-enabling access. The queued call still belongs to the old grant.
	for deadline := time.Now().Add(2 * time.Second); ; {
		a.access.mu.Lock()
		waiting := len(a.access.calls) > 0
		a.access.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			run.op.Unlock()
			<-done
			t.Fatal("report did not reach the endpoint guard")
		}
		time.Sleep(time.Millisecond)
	}
	a.applyConnectionPolicy(run.connection, true)
	a.applyConnectionPolicy(run.connection, false)
	run.op.Unlock()
	if err := <-done; !errors.Is(err, ErrManualOnly) || run.reportSequence != 0 {
		t.Fatalf("revoked report changed sequence: %d, %v", run.reportSequence, err)
	}
	if _, err := a.ReportRSPBridge(writer, report); err != nil {
		t.Fatal(err)
	}
	check(WithControlProof(agent, controlProof(idle)), ErrControlStale)
	if _, err := a.CloseRSPBridge(writer, run.id, bridgeTestOwner); err != nil {
		t.Fatal(err)
	}
	if receipt, err := a.ReportRSPBridge(writer, report); err == nil || receipt != (BridgeReportResult{}) {
		t.Fatalf("ended bridge returned a receipt: %+v, %v", receipt, err)
	}
}

func TestRSPBridgeReportDoesNotRenewExpiredHeartbeat(t *testing.T) {
	a, _ := bridgeFixture(t)
	start, err := a.StartRSPBridge(WithLocalOperator(t.Context()), bridgeRequest())
	if err != nil {
		t.Fatal(err)
	}
	r := a.bridges.runs[start.Status.BridgeID]
	r.mu.Lock()
	r.status.ExpiresAt = time.Now().Add(-time.Second)
	r.mu.Unlock()
	if _, err := a.ReportRSPBridge(WithLocalOperator(t.Context()), BridgeReportRequest{BridgeID: r.id, Owner: bridgeTestOwner, Sequence: 1, Kind: "result", Text: "sum = 7"}); err == nil {
		t.Fatal("expired heartbeat accepted a new report")
	}
	if time.Now().Before(r.snapshot().ExpiresAt) {
		t.Fatal("report extended heartbeat")
	}
}
