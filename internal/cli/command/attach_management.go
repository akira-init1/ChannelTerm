package command

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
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
		c.currentSessionID = view.id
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
	if key == 'a' {
		return c.browse(ctx, func(c matrixConsole) (bool, error) {
			var out strings.Builder
			if err := runAgentActivity(ctx, []string{"--endpoint", view.endpoint}, &out); err != nil {
				return false, err
			}
			page := interactive.Page{Title: "Agent Activity", Scope: "Scope: Entire Host", Summary: strings.TrimSpace(out.String()), Prompt: "ChannelTerm:host:activity> ", Actions: matrixNavigation()}
			return c.interact(ctx, page, nil)
		})
	}
	if key == 'm' {
		return showValvePage(ctx, c, view, mcpListedSession{}, true)
	}
	if key == 'u' {
		return showAgentList(ctx, c, view.endpoint)
	}

	row, err := view.reviewedRegistration(ctx)
	if err != nil {
		return err
	}
	switch key {
	case 'v':
		return showValvePage(ctx, c, view, row, false)
	}
	return errors.New("unknown management page")
}

func showValvePage(ctx context.Context, c matrixConsole, view *mcpAttachSession, row mcpListedSession, hostWide bool) error {
	endpoint := view.endpoint
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		master, err := requestValve(ctx, endpoint, "status", "")
		if err != nil {
			return false, err
		}
		p := interactive.Page{Title: "AI Valve", Scope: inventoryScope("Host: Online", endpoint), Prompt: "ChannelTerm:valve> ", Fields: []interactive.Field{{Label: "Scope"}, {Key: "v", Label: "Open", Kind: interactive.Boolean, Sensitive: true, ConfirmTarget: true}, {Label: "Admission"}}, Actions: matrixNavigation()}
		byID := map[string]valveState{"master": master}
		state := "Closed"
		if *master.Open {
			state = "Open"
		}
		p.Rows = []interactive.Row{{ID: "master", Cells: []string{"Master", onOff(*master.Open), state}}}
		if hostWide {
			p.Title = "Master Valve"
			p.Scope = inventoryScope("Scope: Entire Host", endpoint)
		} else {
			if row.Binding == nil || row.Binding.ID == "" {
				return false, errors.New("Unbound Session: no Channel Valve")
			}
			p.Title = "Channel Valve"
			p.Rows = nil
			channel, err := requestValve(ctx, endpoint, "status", row.Binding.ID)
			if err != nil {
				return false, err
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
			if !hostWide {
				registration, err := view.reviewedRegistration(ctx)
				if err != nil {
					return false, err
				}
				if registration.Generation != row.Generation || !reflect.DeepEqual(registration.Binding, row.Binding) {
					return false, errSessionListChanged
				}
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
		return refresh, err
	})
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

// permissionScope pins a drill-down to the reviewed Agent issuance and grant lifetime.
type permissionScope struct {
	files                       bool
	lifetime, agent, generation string
}

func (d *attachInputDispatcher) permissionPage(ctx context.Context, c matrixConsole, endpoint string, session mcpListedSession, scope permissionScope) error {
	lifetime, files := scope.lifetime, scope.files
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		agents, err := manageAgent(ctx, endpoint, app.AgentRequest{Action: "list"})
		if err != nil {
			return false, err
		}
		p := interactive.Page{Title: "AI Access", Scope: "Session: " + session.Reference + " | Endpoint: " + session.Endpoint + " | Grants: " + lifetime, Prompt: "ChannelTerm:ai> ", Fields: []interactive.Field{{Label: "Agent", Shorten: true}}, Actions: matrixNavigation(), RowActions: []interactive.Field{{Key: "i", Label: "Details", Kind: interactive.ActionField}}}
		if scope.agent != "" {
			p.Title, p.Prompt = "Agent file permissions", "ChannelTerm:ai:files> "
			p.Scope += " | Agent: " + scope.agent
		} else if d != nil {
			view := d.terminal.(interface{ menuAttachment() *mcpAttachSession }).menuAttachment()
			host := "Shared"
			if view.temporaryHost || d.menuView != nil && d.menuView.quitImpact != "" {
				host = "Temporary"
			}
			p.Scope = "Host: " + host + " | " + p.Scope
			live, err := view.reviewedRegistration(ctx)
			if err != nil {
				return false, err
			}
			if live.Generation != session.Generation || !reflect.DeepEqual(live.Binding, session.Binding) {
				return false, errSessionListChanged
			}
			master, err := requestValve(ctx, endpoint, "status", "")
			if err != nil {
				return false, err
			}
			p.Summary = "Master Valve (entire Host): " + onOff(*master.Open)
			if session.Binding != nil && session.Binding.ID != "" {
				channel, err := requestValve(ctx, endpoint, "status", session.Binding.ID)
				if err != nil {
					return false, err
				}
				p.Summary += " | Channel Valve: " + onOff(*channel.Open)
				p.Actions = append(p.Actions, channelAction("v", "Channel Valve"))
			} else {
				p.Summary += " | Channel Valve: Unbound"
			}
			if live.Control != nil {
				p.Summary += " | Control: " + grantStatusLabel(live.Control.State)
			}
			p.Actions = append(p.Actions, channelAction("c", "All collaborations"), channelAction("t", "Take control"), channelAction("a", "Allow new AI operations"), channelAction("h", "Human control"))
			p.RowActions = append(p.RowActions, channelAction("f", "Agent file permissions"), channelAction("c", "Agent collaboration"))
		}
		fields := terminalGrantFields
		if session.Transport != "serial" {
			fields = fields[:3]
		}
		group := "All file permissions"
		if files {
			group = "All terminal permissions"
			fields = serialFileFields
			if session.Transport == "ssh" {
				fields = sshFileFields
			}
		}
		if scope.agent == "" {
			p.Actions = append(p.Actions, channelAction("f", group))
		}
		if session.Binding != nil && session.Binding.ID != "" {
			if session.Transport == "ssh" {
				p.Actions = append(p.Actions, interactive.Field{Key: "l", Label: "Change lifetime", Kind: interactive.ActionField})
			}
			p.RowActions = append(p.RowActions, interactive.Field{Key: "v", Label: "Visibility / login policy", Kind: interactive.ActionField})
		}
		p.BulkBoolean = !files && lifetime == "temporary" && scope.agent == ""
		for _, f := range fields {
			p.Fields = append(p.Fields, interactive.Field{Key: f.key, Label: f.name, Kind: interactive.Boolean, Sensitive: true, ConfirmTarget: true, Bulk: p.BulkBoolean})
		}
		p.Fields = append(p.Fields, interactive.Field{Label: "Effective"})
		var approvals []app.Collaboration
		var collaborationErr error
		if scope.agent == "" && d != nil {
			approvals, collaborationErr = requestCollaborations(ctx, endpoint, app.CollaborationRequest{Action: "list"})
			p.Fields = append(p.Fields, interactive.Field{Label: "Collaboration"})
		}
		views := make(map[string]app.BusinessGrantView)
		for _, agent := range agents.Agents {
			if scope.agent != "" && agent.ID != scope.agent {
				continue
			}
			cells := []string{agent.Name}
			var state app.BusinessGrantView
			if agent.Status == "active" {
				state, err = requestBusinessGrants(ctx, endpoint, grantSubject(session, agent.ID))
				if err != nil {
					return false, err
				}
				if state.Registration != session.Generation {
					return false, errSessionListChanged
				}
				if scope.agent != "" && state.Generation != scope.generation {
					return false, errors.New("Agent credential changed; return to AI Access and refresh")
				}
				views[agent.ID] = state
			}
			var unavailable []string
			for _, f := range fields {
				v := "N/A"
				if !slices.Contains(state.Supported, f.operation) {
					unavailable = append(unavailable, f.key)
				}
				if slices.Contains(state.Supported, f.operation) {
					v = onOff(slices.Contains(selectedGrants(state, lifetime), f.operation))
				}
				cells = append(cells, v)
			}
			cells = append(cells, effectiveGrantLabel(state))
			if scope.agent == "" && d != nil {
				var states []string
				for _, approval := range approvals {
					if approval.AgentID == agent.ID && approval.Issuance == state.Generation && approval.SessionID == session.ID && approval.Registration == session.Generation {
						label := grantStatusLabel(approval.State)
						if approval.Deadline != nil {
							label += " until " + approval.Deadline.Format(time.RFC3339)
						}
						states = append(states, label)
					}
				}
				label := strings.Join(states, ", ")
				if collaborationErr != nil {
					label = "Unavailable"
				} else if label == "" {
					label = "None"
				}
				cells = append(cells, label)
			}
			if state.Generation == "" {
				unavailable = append(unavailable, "c", "f", "v")
			}
			p.Rows = append(p.Rows, interactive.Row{ID: agent.ID, Cells: cells, Unavailable: unavailable})
		}
		if scope.agent != "" && len(views) == 0 {
			return false, errors.New("reviewed Agent is unavailable; return to AI Access and refresh")
		}
		summarizeGrantColumns(&p)
		if !files && lifetime == "persistent" {
			p.Summary += "\nReview persistent grants individually. Group edits require a temporary Session grant."
		}
		refresh, err := c.interact(ctx, p, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
			if cmd.Bulk {
				return bulkTerminalGrants(ctx, c, endpoint, session, cmd, agents.Agents, views, fields)
			}
			if cmd.ID == "" && d != nil {
				switch cmd.Key {
				case "c":
					return true, showCollaborationPage(ctx, c, endpoint, &session, nil)
				case "v":
					return true, d.hostMenuPage('v', c)
				case "h":
					return true, d.controlPage(c)
				case "t", "a":
					kind := interactive.ActionTakeControl
					if cmd.Key == "a" {
						kind = interactive.ActionAllowAI
					}
					d.beginControlRequest(kind)
					return true, nil
				}
			}
			switch cmd.Key {
			case "f":
				if cmd.ID != "" {
					v, ok := views[cmd.ID]
					if !ok {
						return false, errors.New("no active credential")
					}
					return true, d.permissionPage(ctx, c.withParent(), endpoint, session, permissionScope{agent: v.AgentID, generation: v.Generation, files: true, lifetime: lifetime})
				}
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
			if cmd.Key == "i" {
				for _, agent := range agents.Agents {
					if cmd.ID == agent.ID {
						return false, c.details(struct {
							Agent config.AgentPermission
							Grant app.BusinessGrantView
						}{agent, views[cmd.ID]})
					}
				}
			}
			v, ok := views[cmd.ID]
			if !ok {
				return false, errors.New("no active credential for this Agent")
			}
			if cmd.Key == "c" {
				return true, showCollaborationPage(ctx, c.withParent(), endpoint, &session, &v)
			}
			if cmd.Key == "v" {
				return true, reviewResourcePolicy(ctx, c.withParent(), endpoint, v)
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
				yes, err := c.confirmReview(ctx, nil, "", review+"? [Y/n]: ", true)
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
		if d != nil && d.mode != attachInputModeAttach {
			return false, err
		}
		return refresh, err
	})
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

// aiAccessPage keeps Session authorization and human control reachable independently.
func (d *attachInputDispatcher) aiAccessPage(c matrixConsole) error {
	source, ok := d.terminal.(interface{ menuAttachment() *mcpAttachSession })
	if !ok {
		return errors.New("AI Access requires a shared Host attachment")
	}
	view := source.menuAttachment()
	client, ok := view.client.(*instanceMCPClient)
	if !ok || client.management == nil {
		fmt.Fprintln(c.out, "Grant administration requires this Host's operator credential.")
		return d.controlPage(c)
	}
	row, err := view.reviewedRegistration(d.ctx)
	if err != nil {
		return err
	}
	ctx := context.WithValue(d.ctx, attachedManagementKey{}, client.management)
	return d.permissionPage(ctx, c, view.endpoint, row, permissionScope{lifetime: "temporary"})
}

func (d *attachInputDispatcher) hostAgentsPage(c matrixConsole) error {
	source, ok := d.terminal.(interface{ menuAttachment() *mcpAttachSession })
	if !ok {
		return errors.New("Host management requires a shared Host attachment")
	}
	view := source.menuAttachment()
	for {
		master, host := "Unavailable", "Shared"
		if view.temporaryHost || d.menuView != nil && d.menuView.quitImpact != "" {
			host = "Temporary"
		}
		if client, ok := view.client.(*instanceMCPClient); ok && client.management != nil {
			ctx := context.WithValue(d.ctx, attachedManagementKey{}, client.management)
			if state, err := requestValve(ctx, view.endpoint, "status", ""); err == nil {
				master = onOff(*state.Open)
			}
		}
		p := interactive.Page{Title: "Host & Agents", Scope: "Scope: Entire Host | " + publicHostLocation(view.endpoint), Summary: "Host: " + host + " | Master Valve: " + master, Prompt: "ChannelTerm:host> ", Menu: []string{"Agents", "Master Valve", "Activity", "Host Information"}, Descriptions: []string{"Identity, credentials and write admission", "Host-wide AI access control", "Agent activity and audit", "Runtime and endpoint"}, Actions: matrixNavigation()}
		if client, ok := view.client.(*instanceMCPClient); !ok || client.management == nil {
			for i := 0; i < 3; i++ {
				p.Descriptions[i] = "Requires Host operator credential"
			}
		}
		refresh, err := c.interact(d.ctx, p, func(c matrixConsole, s interactive.Selection) (bool, error) {
			switch s.Key {
			case "1":
				return true, d.hostMenuPage('u', c)
			case "2":
				return true, d.hostMenuPage('m', c)
			case "3":
				return false, d.hostMenuPage('a', c)
			case "4":
				return true, c.browse(d.ctx, func(c matrixConsole) (bool, error) {
					var live struct{ Sessions []mcpListedSession }
					if err := view.call(d.ctx, "terminal_list_sessions", map[string]any{}, &live); err != nil {
						return false, err
					}
					info := interactive.Page{Title: "Host Information", Scope: "Scope: Entire Host", Prompt: "ChannelTerm:host:info> ", Property: true,
						Fields: []interactive.Field{{Label: "Endpoint"}, {Label: "Lifetime"}, {Label: "Sessions visible to this attachment"}},
						Rows:   []interactive.Row{{Cells: []string{publicHostLocation(view.endpoint), host, fmt.Sprint(len(live.Sessions))}}}, Actions: matrixNavigation()}
					return c.interact(d.ctx, info, nil)
				})
			}
			return false, nil
		})
		if err != nil || !refresh {
			return err
		}
	}
}
