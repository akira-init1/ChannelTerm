package command

import (
	"context"
	"errors"
	"fmt"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
	"reflect"
	"slices"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

type attachedManagementKey struct{}

// attachedManagement pins administrative HTTP calls to the endpoint and
// credential already authenticated by this unrestricted operator attachment.
type attachedManagement struct{ endpoint, token string }

func (s *mcpAttachSession) menuAttachment() *mcpAttachSession { return s }

func (s *mcpAttachSession) reviewedRegistration(ctx context.Context) (mcpListedSession, error) {
	row, err := s.observedRegistration(ctx)
	if err == nil && (row.Generation == "" || row.State != "open") {
		err = errSessionListChanged
	}
	return row, err
}

func (s *mcpAttachSession) observedRegistration(ctx context.Context) (mcpListedSession, error) {
	var result struct{ Sessions []mcpListedSession }
	if err := s.call(ctx, "terminal_list_sessions", map[string]any{}, &result); err != nil {
		return mcpListedSession{}, err
	}
	for _, row := range result.Sessions {
		if row.ID == s.id && row.Reference == s.reference {
			return row, nil
		}
	}
	return mcpListedSession{}, ErrAttachedSessionNotFound
}

func (d *attachInputDispatcher) hostMenuPage(key byte, c matrixConsole) error {
	source, ok := d.terminal.(interface{ menuAttachment() *mcpAttachSession })
	if !ok {
		return errors.New("This page requires a shared Host attachment.")
	}
	view := source.menuAttachment()
	client, ok := view.client.(*instanceMCPClient)
	if key == 'l' {
		path, err := d.configurationPath()
		if err != nil {
			return err
		}
		c.profileSessions = func(ctx context.Context) ([]mcpListedSession, error) {
			var result struct{ Sessions []mcpListedSession }
			err := view.call(ctx, "terminal_list_sessions", map[string]any{}, &result)
			return result.Sessions, err
		}
		c.attachProfile = func(ctx context.Context, _ config.UserDefaults, row mcpListedSession) error {
			if view.id == row.ID && view.reference == row.Reference {
				return errors.New("already attached to this registration")
			}
			if d.menuView == nil || d.menuView.switchTo == nil {
				return errors.New("attachment switching is unavailable for this console")
			}
			if d.pendingWrites != nil && d.pendingWrites() {
				return errors.New("wait for pending terminal writes before switching")
			}
			yes, err := c.confirmAction(ctx, fmt.Sprintf("Switch from %s to %s (%s)? [y/N] ", interactive.CellText(view.reference), interactive.CellText(row.Reference), interactive.CellText(row.Endpoint)))
			if err != nil || !yes {
				return err
			}
			return d.menuView.switchTo(ctx, row)
		}
		c.scanPorts = listSerialPorts
		c.hostEndpoint = view.endpoint
		sources := listSources{listPorts: func() ([]serialtransport.Port, error) { return listSerialPorts(d.ctx) }, listSessions: func(ctx context.Context, _ string) ([]mcpListedSession, error) { return c.profileSessions(ctx) }}
		var kinds map[string]bool
		if !ok || client.management == nil || view.endpoint != defaultMCPEndpoint {
			kinds = map[string]bool{"profile": true, "session": true}
		}
		return showConnections(d.ctx, c, nil, view.endpoint, path, false, false, true, nil, kinds, sources)
	}
	if !ok || client.management == nil {
		return errors.New("This page requires this Host's unrestricted operator credential.")
	}
	ctx := context.WithValue(d.ctx, attachedManagementKey{}, client.management)
	if key == 'u' {
		return showAgentList(ctx, c, view.endpoint)
	}

	row, err := view.reviewedRegistration(ctx)
	if err != nil {
		return err
	}
	switch key {
	case 'v':
		return showValvePage(ctx, c, view, row)
	case 'p':
		return showPermissionPage(ctx, c, view.endpoint, row)
	case 'g':
		return showCollaborationPage(ctx, c, view.endpoint, &row)
	}
	return errors.New("unknown management page")
}

func showValvePage(ctx context.Context, c matrixConsole, view *mcpAttachSession, row mcpListedSession) error {
	endpoint := view.endpoint
	for {
		master, err := requestValve(ctx, endpoint, "status", "")
		if err != nil {
			return err
		}
		p := interactive.Page{Title: "AI Valve", Scope: inventoryScope("Host: Online", endpoint), Prompt: "ChannelTerm:valve> ", Fields: []interactive.Field{{Label: "Scope"}, {Key: "v", Label: "Open", Kind: interactive.Boolean}, {Label: "Admission"}}, Actions: matrixNavigation()}
		byID := map[string]valveState{"master": master}
		state := "Closed"
		if *master.Open {
			state = "Open"
		}
		p.Rows = []interactive.Row{{ID: "master", Cells: []string{"Master", onOff(*master.Open), state}}}
		if row.Binding != nil && row.Binding.ID != "" {
			channel, err := requestValve(ctx, endpoint, "status", row.Binding.ID)
			if err != nil {
				return err
			}
			state = "Open"
			switch {
			case !*channel.MasterOpen:
				state = "Blocked by Master"
			case !*channel.Open:
				state = "Closed"
			case *channel.ManualOnly:
				state = "Endpoint manual-only"
			}
			byID[channel.ChannelID] = channel
			p.Rows = append(p.Rows, interactive.Row{ID: channel.ChannelID, Cells: []string{row.Binding.Name, onOff(*channel.Open), state}})
		}
		refresh, err := c.interact(ctx, p, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
			original, ok := byID[cmd.ID]
			if !ok {
				return false, errors.New("select a displayed Valve scope")
			}
			want := cmd.Value == "true"
			if *original.Open == want {
				return false, nil
			}
			action := "close"
			if want {
				action = "open"
			}
			yes, err := c.confirmAction(ctx, fmt.Sprintf("%s the %s AI Valve (%s) on %s? [y/N] ", action, original.Scope, cmd.ID, publicHostLocation(endpoint)))
			if err != nil || !yes {
				return false, err
			}
			current, err := requestValve(ctx, endpoint, "status", original.ChannelID)
			if err != nil {
				return false, err
			}
			registration, err := view.reviewedRegistration(ctx)
			if err != nil {
				return false, err
			}
			if registration.Generation != row.Generation || !reflect.DeepEqual(registration.Binding, row.Binding) {
				return false, errSessionListChanged
			}
			if !reflect.DeepEqual(current, original) {
				return false, errors.New("Valve changed; refresh and review")
			}
			result, err := requestValve(ctx, endpoint, action, original.ChannelID)
			if err == nil {
				err = c.details(result)
			}
			return true, err
		})
		if err != nil || !refresh {
			return err
		}
	}
}

type grantField struct{ key, name, operation string }

var terminalGrantFields = []grantField{
	{"r", "Read", "terminal.read"}, {"w", "Write", "terminal.write"}, {"e", "Exec", "terminal.exec"}, {"b", "U-Boot", "terminal.uboot"}, {"x", "RSP", "terminal.rsp"},
}

var serialFileFields = []grantField{{"s", "Serial send", "file.serial.send"}, {"r", "Serial receive", "file.serial.receive"}}
var sshFileFields = []grantField{{"s", "SFTP send", "file.sftp.send"}, {"r", "SFTP receive", "file.sftp.receive"}, {"u", "SCP send", "file.scp.send"}, {"d", "SCP receive", "file.scp.receive"}}

func grantSubject(session mcpListedSession, agent string) app.BusinessGrantRequest {
	q := app.BusinessGrantRequest{Action: "inspect", AgentID: agent}
	if session.Binding != nil && session.Binding.ID != "" {
		q.ChannelID = session.Binding.ID
	} else {
		q.SessionID, q.Registration = session.ID, session.Generation
	}
	return q
}

func selectedGrants(view app.BusinessGrantView, lifetime string) []string {
	if lifetime == "persistent" {
		return view.Persistent
	}
	return view.Temporary
}

func showPermissionPage(ctx context.Context, c matrixConsole, endpoint string, session mcpListedSession) error {
	lifetime := "temporary"
	files := false
	for {
		agents, err := manageAgent(ctx, endpoint, app.AgentRequest{Action: "list"})
		if err != nil {
			return err
		}
		p := interactive.Page{Title: "Business permissions", Scope: lifetime + " | " + session.Reference + " " + session.Endpoint, Prompt: "ChannelTerm:permissions> ", Fields: []interactive.Field{{Label: "Agent"}}, Actions: matrixNavigation(), RowActions: []interactive.Field{{Key: "i", Label: "Details", Kind: interactive.ActionField}}}
		fields := terminalGrantFields
		if session.Transport != "serial" {
			fields = fields[:3]
		}
		group := "File permissions"
		if files {
			group = "Terminal permissions"
			fields = serialFileFields
			if session.Transport == "ssh" {
				fields = sshFileFields
			}
		}
		p.Actions = append(p.Actions, interactive.Field{Key: "f", Label: group, Kind: interactive.ActionField})
		if session.Binding != nil && session.Binding.ID != "" {
			if session.Transport == "ssh" {
				p.Actions = append(p.Actions, interactive.Field{Key: "l", Label: "Change lifetime", Kind: interactive.ActionField})
			}
			p.RowActions = append(p.RowActions, interactive.Field{Key: "v", Label: "Visibility / login policy", Kind: interactive.ActionField})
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
				state, err = requestBusinessGrants(ctx, endpoint, grantSubject(session, agent.ID))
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
					v = onOff(slices.Contains(selectedGrants(state, lifetime), f.operation))
				}
				cells = append(cells, v)
			}
			cells = append(cells, strings.Join(state.Effective, ", ")+" "+state.BlockedBy)
			p.Rows = append(p.Rows, interactive.Row{ID: agent.ID, Cells: cells})
		}
		refresh, err := c.interact(ctx, p, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
			switch cmd.Key {
			case "f":
				files = !files
				return true, nil
			case "l":
				if lifetime == "temporary" {
					supported := false
					for _, v := range views {
						if v.ExecutorID != "" && v.Channel.Backend == "ssh" {
							supported = true
							break
						}
					}
					if !supported {
						return false, errors.New("no designated SSH executor for a persistent grant")
					}
					lifetime = "persistent"
				} else {
					lifetime = "temporary"
				}
				return true, nil
			}
			v, ok := views[cmd.ID]
			if !ok {
				return false, errors.New("no active credential for this Agent")
			}
			if cmd.Key == "v" {
				return true, reviewResourcePolicy(ctx, c, endpoint, v)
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
				if slices.Contains(selectedGrants(v, lifetime), f.operation) == want {
					return false, nil
				}
				action := "revoke"
				if want {
					action = "grant"
				}
				q := grantSubject(session, v.AgentID)
				root := ""
				if want && strings.HasPrefix(f.operation, "file.") {
					if v.Root == "" {
						return false, errors.New("enable a Host file root before granting file access")
					}
					root = v.Root
				}
				review := fmt.Sprintf("%s %s %s for %s on %s (%s)", action, lifetime, f.operation, v.AgentID, session.Reference, session.Generation)
				if root != "" {
					review += " under " + interactive.CellText(root)
				}
				yes, err := c.confirmAction(ctx, review+"? [y/N] ")
				if err != nil || !yes {
					return false, err
				}
				current, err := requestBusinessGrants(ctx, endpoint, q)
				if err != nil {
					return false, err
				}
				if !reflect.DeepEqual(current, v) {
					return false, errors.New("grant target or setting changed; refresh and review")
				}
				q.Action, q.Lifetime, q.Operation, q.Generation, q.ExecutorID, q.Root = action, lifetime, f.operation, v.Generation, v.ExecutorID, root
				if lifetime == "temporary" {
					q.Registration = session.Generation
				}
				if q.ChannelID != "" && want {
					q.Target = &v.Channel
				}
				result, err := requestBusinessGrants(ctx, endpoint, q)
				if err == nil {
					err = c.details(result)
				}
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
