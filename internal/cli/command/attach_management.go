package command

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
)

type attachedManagementKey struct{}

// attachedManagement pins administrative HTTP calls to the endpoint and
// credential already authenticated by this unrestricted operator attachment.
type attachedManagement struct{ endpoint, token string }

func (s *mcpAttachSession) menuAttachment() *mcpAttachSession { return s }

func (s *mcpAttachSession) reviewedRegistration(ctx context.Context) (mcpListedSession, error) {
	var result struct{ Sessions []mcpListedSession }
	if err := s.call(ctx, "terminal_list_sessions", map[string]any{}, &result); err != nil {
		return mcpListedSession{}, err
	}
	for _, row := range result.Sessions {
		if row.ID == s.id && row.Reference == s.reference && row.Generation != "" && row.State == "open" {
			return row, nil
		}
	}
	return mcpListedSession{}, errSessionListChanged
}

func (d *attachInputDispatcher) hostMenuPage(key byte, c matrixConsole) error {
	source, ok := d.terminal.(interface{ menuAttachment() *mcpAttachSession })
	if !ok {
		return errors.New("This page requires a shared Host attachment.")
	}
	view := source.menuAttachment()
	client, ok := view.client.(*instanceMCPClient)
	if key == 'l' {
		for {
			var result struct{ Sessions []mcpListedSession }
			if err := view.call(d.ctx, "terminal_list_sessions", map[string]any{}, &result); err != nil {
				return err
			}
			p := sessionListPage(view.endpoint, result.Sessions)
			p.RowDefault = ""
			if d.menuView != nil && d.menuView.switchTo != nil {
				p.RowDefault = "switch attachment"
			}
			p.Title = "Connections on this Host"
			p.RowActions = []interactive.Field{{Key: "i", Label: "Details", Kind: interactive.ActionField}}
			p.Actions = matrixNavigation()
			refresh, err := c.interact(d.ctx, p, func(cmd interactive.Selection) (bool, error) {
				for _, row := range result.Sessions {
					if row.Generation == cmd.ID {
						if cmd.Key == "" {
							if view.id == row.ID && view.reference == row.Reference {
								return false, errors.New("already attached to this registration")
							}
							if d.pendingWrites != nil && d.pendingWrites() {
								return false, errors.New("wait for pending terminal writes before switching")
							}
							yes, err := c.confirm(d.ctx, fmt.Sprintf("Switch from %s to %s (%s)? [y/N] ", interactive.CellText(view.reference), interactive.CellText(row.Reference), interactive.CellText(row.Endpoint)))
							if err != nil || !yes {
								return false, err
							}
							err = d.menuView.switchTo(d.ctx, row)
							return err == nil, err
						}
						return false, c.details(row)
					}
				}
				return false, errSessionListChanged
			})
			if d.ctx.Err() != nil {
				return d.ctx.Err()
			}
			if err != nil || !refresh {
				return err
			}
		}
	}
	if !ok || client.management == nil {
		return errors.New("This page requires this Host's unrestricted operator credential.")
	}
	ctx := context.WithValue(d.ctx, attachedManagementKey{}, client.management)
	if key == 'u' {
		return showAgentList(ctx, c, view.endpoint)
	}
	if key == 'v' {
		return showValvePage(ctx, c, view.endpoint, "")
	}
	row, err := view.reviewedRegistration(ctx)
	if err != nil {
		return err
	}
	switch key {
	case 'p':
		return showPermissionPage(ctx, c, view.endpoint, row)
	case 'g':
		return showCollaborationPage(ctx, c, view.endpoint, &row)
	}
	return errors.New("unknown management page")
}

func showValvePage(ctx context.Context, c matrixConsole, endpoint, channel string) error {
	for {
		status, err := requestValve(ctx, endpoint, "status", channel)
		if err != nil {
			return err
		}
		p := interactive.Page{Title: "AI Valve", Scope: status.Scope + " " + channel, Prompt: "ChannelTerm:valve> ", Property: true,
			Fields: []interactive.Field{{Key: "v", Label: "Open", Kind: interactive.Boolean}},
			Rows:   []interactive.Row{{Cells: []string{onOff(*status.Open)}}}, Actions: matrixNavigation()}
		refresh, err := c.interact(ctx, p, func(cmd interactive.Selection) (bool, error) {
			want := cmd.Value == "true"
			if *status.Open == want {
				return false, nil
			}
			action := "close"
			if want {
				action = "open"
			}
			yes, err := c.confirm(ctx, fmt.Sprintf("%s the %s AI Valve on %s? [y/N] ", action, status.Scope, interactive.CellText(endpoint)))
			if err != nil || !yes {
				return false, err
			}
			current, err := requestValve(ctx, endpoint, "status", channel)
			if err != nil {
				return false, err
			}
			if *current.Open != *status.Open {
				return false, errors.New("Valve changed; refresh and review")
			}
			_, err = requestValve(ctx, endpoint, action, channel)
			return true, err
		})
		if err != nil || !refresh {
			return err
		}
	}
}

var terminalGrantFields = []struct{ key, name, operation string }{
	{"r", "Read", "terminal.read"}, {"w", "Write", "terminal.write"}, {"e", "Exec", "terminal.exec"}, {"b", "U-Boot", "terminal.uboot"}, {"x", "RSP", "terminal.rsp"},
}

func showPermissionPage(ctx context.Context, c matrixConsole, endpoint string, session mcpListedSession) error {
	for {
		agents, err := manageAgent(ctx, endpoint, app.AgentRequest{Action: "list"})
		if err != nil {
			return err
		}
		p := interactive.Page{Title: "Temporary permissions", Scope: session.Reference + " " + session.Endpoint, Prompt: "ChannelTerm:permissions> ", Fields: []interactive.Field{{Label: "Agent"}}, Actions: matrixNavigation(), RowActions: []interactive.Field{{Key: "i", Label: "Details", Kind: interactive.ActionField}}}
		fields := terminalGrantFields
		if session.Transport != "serial" {
			fields = fields[:3]
		}
		for _, f := range fields {
			p.Fields = append(p.Fields, interactive.Field{Key: f.key, Label: f.name, Kind: interactive.Boolean})
		}
		p.Fields = append(p.Fields, interactive.Field{Label: "Effective"})
		views := make(map[string]app.BusinessGrantView)
		for _, agent := range agents.Agents {
			cells := []string{agent.Name}
			var state app.BusinessGrantView
			if agent.Status == "active" {
				state, err = requestBusinessGrants(ctx, endpoint, app.BusinessGrantRequest{Action: "inspect", SessionID: session.ID, Registration: session.Generation, AgentID: agent.ID})
				if err != nil {
					return err
				}
				if state.Registration != session.Generation {
					return errSessionListChanged
				}
				views[agent.ID] = state
			}
			for _, f := range fields {
				v := "N/A"
				if slices.Contains(state.Supported, f.operation) {
					v = onOff(slices.Contains(state.Temporary, f.operation))
				}
				cells = append(cells, v)
			}
			cells = append(cells, strings.Join(state.Effective, ", ")+" "+state.BlockedBy)
			p.Rows = append(p.Rows, interactive.Row{ID: agent.ID, Cells: cells})
		}
		refresh, err := c.interact(ctx, p, func(cmd interactive.Selection) (bool, error) {
			v, ok := views[cmd.ID]
			if !ok {
				return false, errors.New("no active credential for this Agent")
			}
			if cmd.Key == "i" {
				return false, c.details(v)
			}
			for _, f := range fields {
				if f.key != cmd.Key {
					continue
				}
				if !slices.Contains(v.Supported, f.operation) {
					return false, errors.New("operation unavailable on this registration")
				}
				want := cmd.Value == "true"
				if slices.Contains(v.Temporary, f.operation) == want {
					return false, nil
				}
				action := "revoke"
				if want {
					action = "grant"
				}
				yes, err := c.confirm(ctx, fmt.Sprintf("%s %s for %s on %s (%s)? [y/N] ", action, f.operation, v.AgentID, session.Reference, session.Generation))
				if err != nil || !yes {
					return false, err
				}
				q := app.BusinessGrantRequest{Action: "inspect", SessionID: session.ID, AgentID: v.AgentID, Registration: session.Generation}
				current, err := requestBusinessGrants(ctx, endpoint, q)
				if err != nil {
					return false, err
				}
				if current.Generation != v.Generation || current.ExecutorID != v.ExecutorID || current.Registration != session.Generation || slices.Contains(current.Temporary, f.operation) == want {
					return false, errors.New("grant target or setting changed; refresh and review")
				}
				q.Action, q.Lifetime, q.Operation, q.Generation, q.ExecutorID = action, "temporary", f.operation, v.Generation, v.ExecutorID
				_, err = requestBusinessGrants(ctx, endpoint, q)
				return true, err
			}
			return false, errors.New("unknown grant operation")
		})
		if err != nil || !refresh {
			return err
		}
	}
}

// prepareSwitch verifies both visibility and the ability to read the new
// registration before ending presentation of the original one. It never
// acquires write control or replays input from the previous attachment.
func (s *mcpAttachSession) prepareSwitch(ctx context.Context, row mcpListedSession) (*mcpAttachSession, error) {
	client, ok := s.client.(*instanceMCPClient)
	if !ok || !client.scoped {
		return nil, errors.New("switch requires the active command's authenticated Host instance")
	}
	next, err := attachUsingClient(ctx, client, s.endpoint, s.temporaryHost, "session_id", row.Reference, &row)
	if err != nil {
		return nil, err
	}
	if _, err = next.ReadRecent(ctx, 1); err == nil {
		_, err = next.ReadRecentActivity(ctx, 1)
	}
	if err != nil {
		return nil, errors.Join(err, next.Close())
	}
	return next, nil
}
