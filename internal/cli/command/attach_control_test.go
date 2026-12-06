package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

type controlAttachFixture struct {
	fakeAttachSession
	status        app.ControlStatus
	action        func(attachControlRequest) (attachControlReply, error)
	commandActive bool
}

func TestMCPAttachReadsTakeoverOutcomeByCapturedSessionID(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	view, err := newMCPAttachSession(t.Context(), host.server.URL, "board")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = view.Close() }()
	client := view.(*mcpAttachSession)
	target, err := client.controlStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if target.SessionID == client.reference {
		t.Fatal("fixture needs a live registration distinct from the Session ID")
	}
	if _, err := client.controlAction(t.Context(), attachControlRequest{action: "takeover", target: target}); err != nil {
		t.Fatal(err)
	}
	reply, err := client.controlAction(t.Context(), attachControlRequest{action: "result", target: target})
	if err != nil || reply.result.SessionID != target.SessionID {
		t.Fatalf("captured outcome: %+v, %v", reply.result, err)
	}
	t.Setenv(httpAuthTokenEnvVar, "ctm_fixture")
	args := []string{"result", "--endpoint", host.server.URL, target.SessionID, target.Version, target.OperationID}
	var receipt bytes.Buffer
	if err := runControl(t.Context(), args, &receipt); err != nil {
		t.Fatal(err)
	}
	var observed app.ControlResult
	if err := json.Unmarshal(receipt.Bytes(), &observed); err != nil || observed != reply.result {
		t.Fatalf("standalone receipt %+v, want %+v: %v", observed, reply.result, err)
	}
	args[4] = "incorrect-generation"
	if err := runControl(t.Context(), args, &receipt); err == nil {
		t.Fatal("an unknown generation returned a receipt")
	}
}

func TestMCPAttachReportsOriginalCleanupFailure(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	attached := newAttachedForTest(t, host.server.URL)
	defer attached.Close()
	client := attached.(*mcpAttachSession)
	ctx := t.Context()
	idle, err := client.controlStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var active struct{ Control app.ControlStatus }
	remote := client.client.(*instanceMCPClient)
	err = remote.controlCall(ctx, map[string]any{"session_id": client.reference, "action": "begin", "version": idle.Version}, &active)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write(session.WriteRequest{Actor: "user", Data: []byte("fixture")}); err != nil {
		t.Fatal(err)
	}
	info := host.manager.ListInfo()[0]
	if err := host.manager.BindResource(info.ID, info.Generation, "fixture", func() error { return errors.New("private cleanup detail") }); err != nil {
		t.Fatal(err)
	}
	request := attachControlRequest{action: "takeover", target: active.Control}
	reply, err := client.controlAction(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	request.action = "result"
	for deadline := time.Now().Add(3 * time.Second); reply.result.Status == "stopping" && time.Now().Before(deadline); {
		reply, err = client.controlAction(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		if reply.result.Status == "stopping" {
			time.Sleep(time.Millisecond)
		}
	}
	if reply.result.Status != "failed" || reply.result.Recovery != "close_failed" || reply.result.RetryAllowed {
		t.Fatal(reply.result)
	}
	var raw map[string]any
	if err := remote.controlCall(ctx, map[string]any{"action": "result", "session_id": info.ID, "version": active.Control.Version, "operation_id": active.Control.OperationID}, &raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprint(raw), "private cleanup detail") {
		t.Fatalf("MCP disclosed internal cleanup error: %v", raw)
	}
}

func (f *controlAttachFixture) controlStatus(context.Context) (app.ControlStatus, error) {
	return f.status, nil
}
func (f *controlAttachFixture) controlAction(_ context.Context, q attachControlRequest) (attachControlReply, error) {
	return f.action(q)
}
func (f *controlAttachFixture) terminalCommandActive() bool { return f.commandActive }

func TestAttachControlPinsConfirmedTargetAndDiscardsInput(t *testing.T) {
	old := app.ControlStatus{SessionID: "original", Version: "v1", OperationID: "operation1", Writable: true}
	f := &controlAttachFixture{status: old, commandActive: true}
	calls := make(chan attachControlRequest, 8)
	release := make(chan struct{})
	f.action = func(q attachControlRequest) (attachControlReply, error) {
		calls <- q
		<-release
		return attachControlReply{result: app.ControlResult{SessionID: q.target.SessionID, Version: q.target.Version, OperationID: q.target.OperationID, Status: "taken_over", Recovery: "restored"}}, nil
	}
	var out bytes.Buffer
	d := newAttachInputDispatcherWithPump(context.Background(), nil, f, func(p []byte) error { _, err := out.Write(p); return err }, nil, func() {}, nil)
	d.dispatch([]byte("ignored"))
	d.beginControlRequest(interactive.ActionTakeControl)
	if d.mode != attachInputModeControlConfirm || !strings.Contains(out.String(), "original") {
		t.Fatal(out.String())
	}
	// Operation completion/selection changes after confirmation opens must not retarget.
	f.status = app.ControlStatus{SessionID: "successor", Version: "v2", OperationID: "operation2", Writable: false}
	d.dispatch([]byte("yignored"))
	q := <-calls
	if q.target != old || q.action != "takeover" {
		t.Fatalf("retargeted: %+v", q)
	}
	d.dispatch([]byte("pending-input"))
	close(release)
	select {
	case reply := <-d.controlDone:
		d.finishControlRequest(reply)
	case <-time.After(time.Second):
		t.Fatal("worker did not finish")
	}
	if !d.controlInputPaused {
		t.Fatal("read-only observation enabled input")
	}
	d.dispatch([]byte("still-ignored"))
	d.beginControlRequest(interactive.ActionControlResult)
	q = <-calls
	if q.target != old || q.action != "result" {
		t.Fatalf("query retargeted: %+v", q)
	}
	d.finishControlRequest(<-d.controlDone)
	if got := f.writtenData(); len(got) != 0 {
		t.Fatalf("shortcut/paste reached remote: %q", got)
	}
}

func TestAttachControlDenialKeepsInputPausedAndAllowIsExplicit(t *testing.T) {
	f := &controlAttachFixture{status: app.ControlStatus{SessionID: "s", Version: "v", Writable: true}}
	count := 0
	f.action = func(q attachControlRequest) (attachControlReply, error) {
		count++
		if q.action == "allow" {
			return attachControlReply{control: f.status}, nil
		}
		return attachControlReply{}, errors.New("permission denied")
	}
	var out bytes.Buffer
	d := newAttachInputDispatcherWithPump(context.Background(), nil, f, func(p []byte) error { _, err := out.Write(p); return err }, nil, func() {}, nil)
	d.beginControlRequest(interactive.ActionTakeControl)
	d.dispatch([]byte("nnever-send"))
	if count != 0 {
		t.Fatal("dismissed request sent")
	}
	d.beginControlRequest(interactive.ActionTakeControl)
	d.dispatch([]byte("y"))
	d.finishControlRequest(<-d.controlDone)
	d.dispatch([]byte("stale-input"))
	if !d.controlInputPaused || len(f.writtenData()) != 0 {
		t.Fatal("denial replayed input")
	}
	d.beginControlRequest(interactive.ActionAllowAI)
	d.dispatch([]byte("yold-tail"))
	d.finishControlRequest(<-d.controlDone)
	if count != 2 || d.controlInputPaused {
		t.Fatal("explicit allow failed")
	}
	d.dispatch([]byte("new"))
	if got := string(f.writtenData()); got != "new" {
		t.Fatalf("input = %q", got)
	}
}

func TestAttachShowsCleanupEvidenceAndKeepsInputPaused(t *testing.T) {
	for _, tc := range []struct{ status, recovery, message string }{
		{"stopping", "session_closing", "cleanup in progress"},
		{"failed", "session_closed", "original Session closed"},
		{"failed", "close_failed", "cleanup failed"},
		{"failed", "close_unknown", "cleanup outcome unknown"},
		{"taken_over", "close_unknown", "pending or unknown"},
	} {
		var out bytes.Buffer
		f := &controlAttachFixture{status: app.ControlStatus{Writable: true}}
		d := newAttachInputDispatcherWithPump(t.Context(), nil, f, func(p []byte) error { _, err := out.Write(p); return err }, nil, func() {}, nil)
		d.controlInputPaused = true
		d.finishControlRequest(attachControlReply{result: app.ControlResult{Status: tc.status, Recovery: tc.recovery}})
		if !strings.Contains(out.String(), tc.message) || !d.controlInputPaused {
			t.Fatal(tc, out.String())
		}
	}
}

func TestControlPageRequiresFreshInputAfterReview(t *testing.T) {
	f := &controlAttachFixture{status: app.ControlStatus{SessionID: "original", Version: "v1", OperationID: "op"}}
	rows := make(chan attachInputResult, 1)
	rows <- attachInputResult{data: []byte("t\ry\r")}
	var output bytes.Buffer
	drains := 0
	pump := &attachInputPump{results: rows, restart: func(*attachInputPump) error { drains++; return nil }}
	d := newAttachInputDispatcherWithPump(t.Context(), pump, f, func(p []byte) error { _, err := output.Write(p); return err }, nil, func() {}, nil)
	if !d.dispatch([]byte("\x1dt\ry\r")) || d.mode != attachInputModeControlConfirm || drains != 1 || !strings.Contains(output.String(), "original") {
		t.Fatal(output.String(), d.mode, drains)
	}
	d.dispatch([]byte("\x03ySHOULD-NOT-WRITE"))
	if d.controlDone != nil || d.controlDraft != nil || len(f.writtenData()) != 0 {
		t.Fatal("cancel or pasted input escaped the confirmation")
	}
}

func TestPermissionReadFieldDoesNotRefreshList(t *testing.T) {
	p := interactive.Page{Fields: []interactive.Field{{Key: "r", Label: "Read", Kind: interactive.Boolean}}, Rows: []interactive.Row{{ID: "agent1", Cells: []string{"OFF"}}}, Actions: matrixNavigation()}
	c := matrixConsole{out: new(bytes.Buffer), prompt: func(context.Context, string) (string, error) { return "1r+", nil }}
	called := false
	_, err := c.interact(t.Context(), p, func(c matrixConsole, s interactive.Selection) (bool, error) {
		called = s.ID == "agent1" && s.Value == "true"
		return true, nil
	})
	if err != nil || !called {
		t.Fatal("permission field was intercepted by page navigation", err)
	}
}
