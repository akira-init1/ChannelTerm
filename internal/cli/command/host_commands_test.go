package command

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestHostCommandRejectsRemoteAndAmbiguousRequests(t *testing.T) {
	for _, args := range [][]string{{"list", "--endpoint", "1111"}, {"status", "unknown"}, {"restart", "--endpoint", "http://192.0.2.1:1111/mcp"}, {"start", "--endpoint", "http://user:pass@127.0.0.1:1111/mcp"}, {"stop", "--json"}, {"doctor", "--endpoint", "0"}} {
		if err := runHostCommand(context.Background(), args, nil, io.Discard); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
}

func TestHostReports(t *testing.T) {
	var out bytes.Buffer
	v := hostView{Record: newHostRecord(defaultMCPListen, defaultMCPPath), Runtime: &hostRuntimeInfo{Source: "cli", IdleTimeout: 300}}
	if err := printHostReports(&out, []hostView{v}, true); err != nil {
		t.Fatal(err)
	}
	var reports []hostReport
	if err := json.Unmarshal(out.Bytes(), &reports); err != nil || len(reports) != 1 || reports[0].Runtime.Source != "cli" || reports[0].Sessions == nil || reports[0].Endpoint != defaultMCPEndpoint {
		t.Fatalf("report: %s (%v)", out.String(), err)
	}
	out.Reset()
	if err := printHostReports(&out, nil, true); err != nil || out.String() != "[]\n" {
		t.Fatal(out.String(), err)
	}
}

// TestSessionListErrorNotice checks the smallest supported terminal size.
func TestSessionListErrorNotice(t *testing.T) {
	const want = "Upgrade and restart Host after sessions end."
	err := fmt.Errorf("connect MCP endpoint: %w", incompatibleHostError{})
	m := sessionList{notice: sessionListErrorNotice(err)}
	m.refresh(hostView{Sessions: []hostSession{{ID: "a"}, {ID: "b"}}}, nil)
	lines := m.lines(8)
	if len(lines) > 8 || !slices.Contains(lines, want) || clippedMenuLine(overviewValue(want), 48-1) != want {
		t.Fatalf("upgrade notice missing or clipped: %q", lines)
	}
	if got := sessionListErrorNotice(context.Canceled); got != context.Canceled.Error() {
		t.Fatalf("unexpected cancellation notice: %q", got)
	}
}

func TestSessionListDoesNotRetargetConfirmation(t *testing.T) {
	var m sessionList
	a, b := hostSession{ID: "a"}, hostSession{ID: "b"}
	v := hostView{Record: newHostRecord(defaultMCPListen, defaultMCPPath), Sessions: []hostSession{a, b}}
	m.refresh(v, nil)
	m.confirm = true
	v.Sessions = []hostSession{b, a}
	m.refresh(v, nil)
	if !m.confirm || m.selected != 1 {
		t.Fatal("selection lost")
	}
	v.Sessions = []hostSession{b}
	m.refresh(v, nil)
	if m.confirm || m.selected != 0 {
		t.Fatal("confirmation transferred to another Session")
	}
}

func TestInteractiveCommandsRejectNonTerminalOrIncompatibleFlags(t *testing.T) {
	for _, args := range [][]string{{"list", "-i"}, {"list", "--interactive", "--json"}, {"mcp", "status", "--watch", "--json"}, {"mcp", "status", "--watch"}, {"keep"}, {"unkeep", "a", "b"}} {
		if err := Run(context.Background(), args, new(bytes.Buffer), io.Discard, io.Discard); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestHostCountdownAndPauseAreDistinct(t *testing.T) {
	var out bytes.Buffer
	v := hostView{Record: newHostRecord(defaultMCPListen, defaultMCPPath), Runtime: &hostRuntimeInfo{Source: "cli", IdleTimeout: 15, Reason: "terminal attached"}}
	if err := printHostReports(&out, []hostView{v}, false); err != nil || !strings.Contains(out.String(), "Paused (terminal attached)") {
		t.Fatal(out.String(), err)
	}
	seconds := int64(12)
	v.Runtime.Remaining = &seconds
	out.Reset()
	if err := printHostReports(&out, []hostView{v}, false); err != nil || !strings.Contains(out.String(), "Countdown 12s / 15s") {
		t.Fatal(out.String(), err)
	}
}

func TestHostReportImmediateExit(t *testing.T) {
	var out bytes.Buffer
	info := &hostRuntimeInfo{Source: "cli", Usage: map[string]sessionRuntime{}, Reason: "terminal attached"}
	v := hostView{Record: newHostRecord(defaultMCPListen, defaultMCPPath), Runtime: info}
	if err := printHostReports(&out, []hostView{v}, false); err != nil || !strings.Contains(out.String(), "Immediate when idle (terminal attached)") {
		t.Fatal(out.String(), err)
	}
}

func TestAgentCountdownAndTerminalPolicy(t *testing.T) {
	var out bytes.Buffer
	left := int64(292)
	info := &hostRuntimeInfo{Source: "agent", AgentIdleTimeout: 300, Remaining: &left, Usage: map[string]sessionRuntime{}}
	v := hostView{Record: newHostRecord(defaultMCPListen, defaultMCPPath), Runtime: info}
	if err := printHostReports(&out, []hostView{v}, false); err != nil || !strings.Contains(out.String(), "Agent idle timeout 300s  After last terminal 0s") || !strings.Contains(out.String(), "Countdown 292s") {
		t.Fatal(out.String(), err)
	}
}
