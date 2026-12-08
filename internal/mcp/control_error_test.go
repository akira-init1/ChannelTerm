package mcp

import (
	"errors"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
)

func TestPermissionRecoveryGuidance(t *testing.T) {
	for _, c := range []struct {
		err   error
		hint  string
		grant bool
	}{{app.ErrDevicePermissionDenied, "AI Integration", true}, {app.ErrClientPermissionDenied, "operation grant", false}, {app.ErrAgentPaused, "Ctrl+] a", false}, {app.ErrLeaseNotOwned, "holder", false}} {
		r := errorResult("terminal_exec", c.err)
		e := r.StructuredContent.(map[string]any)["error"].(map[string]any)
		message := e["message"].(string)
		if !strings.Contains(message, c.hint) || strings.Contains(message, "clients grant") != c.grant {
			t.Fatal(message)
		}
	}
}

func TestControlErrorsForbidAutomaticRetry(t *testing.T) {
	for _, err := range []error{app.ErrControlStale, app.ErrControlRequired, app.ErrControlBusy, app.ErrAgentPaused, app.ErrControlInterrupted} {
		result := errorResult("terminal_write", err)
		detail := result.StructuredContent.(map[string]any)["error"].(map[string]any)
		if !result.IsError || detail["retry_allowed"] != false || detail["requestable"] == true {
			t.Fatalf("unsafe error: %#v", detail)
		}
	}
}

func TestDenialDiagnosticsPreserveLegacyErrors(t *testing.T) {
	tests := []struct {
		err          error
		code, reason string
	}{
		{app.ErrValveClosed, "valve_closed", ""},
		{app.ErrChannelValveClosed, "permission_denied", ""},
		{app.ErrManualOnly, "manual_only", ""},
		{app.ErrDevicePermissionDenied, "permission_denied", "write_ceiling"},
		{app.ErrCollaborationRequired, "permission_denied", "collaboration_required"},
		{app.ErrChannelDisconnected, "channel_disconnected", ""},
		{errors.Join(app.ErrControlInterrupted, app.ErrRequestableSSHRead), "user_interrupted", ""},
	}
	for _, tc := range tests {
		r := errorResult("terminal_write", tc.err)
		d := r.StructuredContent.(map[string]any)["error"].(map[string]any)
		reason, _ := d["reason"].(string)
		if !r.IsError || d["code"] != tc.code || d["tool"] != "terminal_write" || reason != tc.reason ||
			d["requestable"] == true || d["required_operation"] != nil || !strings.Contains(resultText(t, r), d["message"].(string)) {
			t.Errorf("%v: %#v", tc.err, d)
		}
	}
}
