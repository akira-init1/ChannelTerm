package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
)

func runCollaborationList(ctx context.Context, args []string, input io.Reader, out io.Writer) error {
	f := flag.NewFlagSet("collab list", flag.ContinueOnError)
	f.SetOutput(out)
	endpoint := f.String("endpoint", "", "executing Host MCP URL")
	plain := f.Bool("plain", false, "print one table of approvals")
	raw := f.Bool("json", false, "print one JSON array of approval receipts")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 || *plain && *raw {
		return errors.New("collab list accepts an endpoint and one output mode")
	}
	c := standaloneMatrix(input, out, *plain || *raw)
	if *raw || !*plain && c.prompt == nil {
		rows, err := requestCollaborations(ctx, *endpoint, app.CollaborationRequest{Action: "list"})
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(rows)
	}
	return showCollaborationPage(ctx, c, *endpoint, nil, nil)
}

func showCollaborationPage(ctx context.Context, c matrixConsole, endpoint string, session *mcpListedSession, agent *app.BusinessGrantView) error {
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		rows, err := requestCollaborations(ctx, endpoint, app.CollaborationRequest{Action: "list"})
		if err != nil {
			return false, err
		}
		if session != nil {
			rows = slices.DeleteFunc(rows, func(r app.Collaboration) bool {
				return r.SessionID != session.ID || r.Registration != session.Generation || agent != nil && (r.AgentID != agent.AgentID || r.Issuance != agent.Generation)
			})
		}
		p := interactive.Page{Title: "Collaboration approvals", Scope: endpoint, Prompt: "ChannelTerm:collab> ", Fields: []interactive.Field{{Label: "Agent"}, {Label: "Session"}, {Label: "Effects"}, {Label: "State"}, {Label: "Expires"}},
			RowActions: []interactive.Field{{Key: "i", Label: "Receipt", Kind: interactive.ActionField}, {Key: "p", Label: "Pause", Sensitive: true, Kind: interactive.ActionField}, {Key: "u", Label: "Resume", Sensitive: true, Kind: interactive.ActionField}, {Key: "x", Label: "End", Sensitive: true, Kind: interactive.ActionField}}, Actions: matrixNavigation()}
		if agent != nil {
			p.Scope = session.Reference + " | Agent: " + agent.AgentID
		}
		if session != nil && agent == nil {
			p.Actions = append(p.Actions, interactive.Field{Key: "a", Label: "Agent effects", Kind: interactive.ActionField})
		}
		for _, r := range rows {
			effects := strings.Join(r.Effects, ", ")
			if len(r.Effects) > 1 {
				effects = "GROUPED " + effects
			}
			expires := "Manual"
			if r.Deadline != nil {
				expires = r.Deadline.Local().Format(time.RFC3339)
			}
			p.Rows = append(p.Rows, interactive.Row{ID: r.ID, Cells: []string{r.AgentID, r.SessionID, effects, r.State, expires}})
		}
		refresh, err := c.interact(ctx, p, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
			if cmd.Key == "a" && session != nil {
				return true, editApprovalEffects(ctx, c, endpoint, *session)
			}
			for _, r := range rows {
				if cmd.ID != r.ID {
					continue
				}
				if cmd.Key == "i" {
					return false, c.details(r)
				}
				action := map[string]string{"p": "pause", "u": "resume", "x": "end"}[cmd.Key]
				return true, changeReviewedApproval(ctx, c, endpoint, action, r)
			}
			return false, errors.New("approval unavailable; refresh")
		})
		return refresh, err
	})
}

func changeReviewedApproval(ctx context.Context, c matrixConsole, endpoint, action string, r app.Collaboration) error {
	yes, err := c.confirmAction(ctx, fmt.Sprintf("%s approval %s for all its effects (%s)? [y/N] ", action, interactive.CellText(r.ID), interactive.CellText(strings.Join(r.Effects, ", "))))
	if err != nil || !yes {
		return err
	}
	current, err := requestCollaborations(ctx, endpoint, app.CollaborationRequest{Action: "status", ID: r.ID})
	if err != nil {
		return err
	}
	if len(current) != 1 || current[0].ID != r.ID {
		return errors.New("approval unavailable; refresh and review")
	}
	now := current[0]
	if now.State != r.State || now.Registration != r.Registration || now.Issuance != r.Issuance || !slices.Equal(now.Effects, r.Effects) {
		return errors.New("approval changed; refresh and review its full scope")
	}
	_, err = requestCollaborations(ctx, endpoint, app.CollaborationRequest{Action: action, ID: r.ID})
	return err
}

func editApprovalEffects(ctx context.Context, c matrixConsole, endpoint string, session mcpListedSession) error {
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		approvals, err := requestCollaborations(ctx, endpoint, app.CollaborationRequest{Action: "list"})
		if err != nil {
			return false, err
		}
		refresh, err := approvalEffectsPage(ctx, c, endpoint, session, approvals)
		return refresh, err
	})
}

func approvalEffectsPage(ctx context.Context, c matrixConsole, endpoint string, session mcpListedSession, approvals []app.Collaboration) (bool, error) {
	agents, err := manageAgent(ctx, endpoint, app.AgentRequest{Action: "list"})
	if err != nil {
		return false, err
	}
	p := interactive.Page{Title: "Approve individual effects", Scope: session.Reference + " | default duration 1h", BooleanArgument: true, Prompt: "ChannelTerm:collab:effects> ",
		Fields: []interactive.Field{{Label: "Agent"}, {Key: "w", Label: "Write", Kind: interactive.Boolean, Sensitive: true}, {Key: "e", Label: "Exec", Kind: interactive.Boolean, Sensitive: true}}, Actions: matrixNavigation()}
	type agentScope struct {
		grant   app.BusinessGrantView
		effects map[string]app.Collaboration
	}
	targets := map[string]agentScope{}
	for _, agent := range agents.Agents {
		if agent.Status != "active" {
			continue
		}
		grant, err := requestBusinessGrants(ctx, endpoint, app.BusinessGrantRequest{Action: "inspect", AgentID: agent.ID, SessionID: session.ID, Registration: session.Generation})
		if err != nil {
			return false, err
		}
		if grant.Registration != session.Generation {
			return false, errSessionListChanged
		}
		s := agentScope{grant: grant, effects: map[string]app.Collaboration{}}
		cells := []string{agent.Name}
		for _, effect := range []string{"terminal.write", "terminal.exec"} {
			label := "OFF"
			for _, r := range approvals {
				if r.SessionID == session.ID && r.Registration == session.Generation && r.State != "ended" && r.AgentID == agent.ID && r.Issuance == grant.Generation && slices.Contains(r.Effects, effect) {
					label = r.State
					if len(r.Effects) > 1 {
						label = "GROUPED " + label
					}
					s.effects[effect] = r
				}
			}
			cells = append(cells, label)
		}
		targets[agent.ID] = s
		p.Rows = append(p.Rows, interactive.Row{ID: agent.ID, Cells: cells})
	}
	return c.interact(ctx, p, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
		s := targets[cmd.ID]
		op := "terminal.exec"
		if cmd.Key == "w" {
			op = "terminal.write"
		}
		r, exists := s.effects[op]
		if cmd.Value == "false" {
			if !exists {
				return false, nil
			}
			if len(r.Effects) != 1 {
				return false, errors.New("GROUPED approval: review the complete receipt and end its CA-ID explicitly")
			}
			return true, changeReviewedApproval(ctx, c, endpoint, "end", r)
		}
		if exists {
			return false, nil
		}
		duration := cmd.Argument
		if duration == "" {
			duration = "1h"
		}
		if duration != "manual" {
			v, err := time.ParseDuration(duration)
			if err != nil || v <= 0 {
				return false, errors.New("use a positive duration such as 2h, or manual")
			}
		}
		yes, err := c.confirmAction(ctx, fmt.Sprintf("Approve %s for %s on %s for %s? [y/N] ", op, cmd.ID, session.Reference, duration))
		if err != nil || !yes {
			return false, err
		}
		current, err := requestCollaborations(ctx, endpoint, app.CollaborationRequest{Action: "list"})
		if err != nil {
			return false, err
		}
		for _, approval := range current {
			if approval.SessionID == session.ID && approval.Registration == session.Generation && approval.AgentID == cmd.ID && approval.Issuance == s.grant.Generation && approval.State != "ended" && slices.Contains(approval.Effects, op) {
				return false, errors.New("approval changed; refresh and review")
			}
		}
		_, err = requestCollaborations(ctx, endpoint, app.CollaborationRequest{Action: "start", AgentID: cmd.ID, SessionID: session.ID, Registration: session.Generation, Issuance: s.grant.Generation, Effects: []string{op}, Duration: duration})
		return true, err
	})
}
