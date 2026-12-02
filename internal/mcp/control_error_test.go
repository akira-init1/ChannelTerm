package mcp

import (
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
		if !result.IsError || detail["retry_allowed"] != false {
			t.Fatalf("unsafe error: %#v", detail)
		}
	}
}
