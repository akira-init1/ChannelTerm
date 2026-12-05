package command

import (
	"context"
	"fmt"
	"strings"
)

// statusBarText uses a targetless public list, so observation neither renews
// control nor registers another Session use. Matching also pins the original
// never-reused registration; a replacement target must not look like this one.
func (s *mcpAttachSession) statusBarText(ctx context.Context) (string, error) {
	item, err := s.observedRegistration(ctx)
	if err != nil {
		return "", err
	}
	target := bindingLabel(item) + " | " + statusCells(item.Endpoint, 32) + " | " + item.Reference
	state := "control unknown"
	if c := item.Control; c != nil && c.SessionID == item.ID && c.Version != "" {
		access := "read-only"
		if c.Writable && item.State == "open" {
			access = "input allowed"
		}
		owner := c.Client.Kind

		if c.Client.Name != "" {
			owner += "/" + statusCells(c.Client.Name, 8)
		}
		parts := []string{access}
		if owner != "" {
			parts = append(parts, owner)
		}
		if c.State != "" && c.State != "idle" {
			parts = append(parts, c.State)
		}
		if item.State != "open" {
			parts = append(parts, item.State)
		}
		if c.AIPaused {
			parts = append(parts, "AI paused")
		}
		if item.Lease != nil {
			parts = append(parts, "op="+item.Lease.Type)
		} else if c.OperationID != "" {
			parts = append(parts, "op="+statusCells(c.OperationID, 8))
		}
		state = strings.Join(parts, " | ")
	}
	return fmt.Sprintf("%s | %s | Ctrl+] Menu", target, state), nil
}

func bindingLabel(row mcpListedSession) string {
	if row.Binding == nil {
		return "Channel unknown"
	}
	if row.Binding.ID == "" {
		return "Unbound"
	}
	return statusCells(row.Binding.Name, 32)
}
