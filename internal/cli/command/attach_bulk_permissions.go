package command

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func grantStatusLabel(raw string) string {
	if raw == "" {
		return "Unknown"
	}
	s := strings.ReplaceAll(interactive.CellText(raw), "_", " ")
	first, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(first)) + s[size:]
}

func effectiveGrantLabel(v app.BusinessGrantView) string {
	switch v.BlockedBy {
	case "master_valve_closed":
		return "Blocked by Master Valve (entire Host)"
	case "channel_valve_closed":
		return "Blocked by Channel Valve"
	case "":
	default:
		return "Blocked: " + grantStatusLabel(v.BlockedBy)
	}
	if v.Generation == "" {
		return "Unavailable"
	}
	if len(v.Effective) == 0 {
		return "None"
	}
	var labels []string
	for _, op := range v.Effective {
		label := op
		for _, fields := range [][]grantField{terminalGrantFields, serialFileFields, sshFileFields} {
			if i := slices.IndexFunc(fields, func(f grantField) bool { return f.operation == op }); i >= 0 {
				label = fields[i].name
				break
			}
		}
		labels = append(labels, label)
	}
	return strings.Join(labels, ", ")
}

// Only the effective projection and the absence of collaboration can be shared.
// Leave active approvals beside their Agent even when their labels happen to match.
func summarizeGrantColumns(p *interactive.Page) {
	if len(p.Rows) == 0 {
		return
	}
	var summary []string
	for j := 0; j < len(p.Fields); j++ {
		label := p.Fields[j].Label
		value := p.Rows[0].Cells[j]
		if label != "Effective" && !(label == "Collaboration" && value == "None") {
			continue
		}
		if slices.ContainsFunc(p.Rows, func(row interactive.Row) bool { return row.Cells[j] != value }) {
			continue
		}
		summary = append(summary, label+": "+value)
		p.Fields = slices.Delete(p.Fields, j, j+1)
		for i := range p.Rows {
			r := &p.Rows[i]
			r.Cells = slices.Delete(r.Cells, j, j+1)
		}
		j--
	}
	p.Summary = strings.TrimSpace(p.Summary + "\n" + strings.Join(summary, "\n"))
}

type reviewedGrantRow struct {
	agent   config.AgentPermission
	view    app.BusinessGrantView
	old     map[string]bool
	changes int
}

// The immutable plan is built in display order. Re-enumeration may veto a
// reviewed target but cannot add participants. Each write is conditional on
// one Agent's old terminal bits under the Host's grant publication lock.
func bulkTerminalGrants(ctx context.Context, c matrixConsole, endpoint string, session mcpListedSession, cmd interactive.Selection, agents []config.AgentPermission, views map[string]app.BusinessGrantView, fields []grantField) (bool, error) {
	if c.review == nil || !c.review.page.BulkBoolean {
		return false, errors.New("bulk editing is unavailable for this scope")
	}
	p := c.review.page
	want := cmd.Value == "true"
	verb := "Disable"
	action := "revoke"
	if want {
		verb, action = "Enable", "grant"
	}
	byID := make(map[string]config.AgentPermission, len(agents))
	for _, agent := range agents {
		byID[agent.ID] = agent
	}
	operations := make(map[string]string, len(fields))
	for _, f := range fields {
		operations[f.key] = f.operation
	}
	var plan []reviewedGrantRow
	var body strings.Builder
	fmt.Fprintf(&body, "Bulk edit: %s terminal permissions\n", verb)
	ids := map[string]bool{}
	marks := map[string]map[string]bool{}
	changed, already, excluded := 0, 0, 0
	for _, r := range p.Rows {
		if cmd.ID != "" && cmd.ID != r.ID {
			continue
		}
		item := reviewedGrantRow{agent: byID[r.ID], view: views[r.ID], old: map[string]bool{}}
		fmt.Fprintf(&body, "\n%s (%s)\n", interactive.CellText(item.agent.Name), r.ID)
		var changing []string
		for _, bit := range p.BulkFields(r) {
			if bit.Excluded != "" {
				fmt.Fprintf(&body, "  %s: skipped (%s)\n", bit.Field.Label, bit.Excluded)
				excluded++
				continue
			}
			item.old[operations[bit.Field.Key]] = bit.Current
			if bit.Current == want {
				already++
				continue
			}
			if marks[r.ID] == nil {
				marks[r.ID] = map[string]bool{}
			}
			marks[r.ID][bit.Field.Key] = true
			ids[r.ID] = true
			changing = append(changing, bit.Field.Label)
			item.changes++
			changed++
		}
		switch {
		case len(changing) == 0 && len(item.old) > 0:
			fmt.Fprintf(&body, "  Already %s\n", onOff(want))
		case cmd.ID != "":
			for _, label := range changing {
				fmt.Fprintf(&body, "  %s: %s -> %s\n", label, onOff(!want), onOff(want))
			}
		case len(changing) > 0:
			fmt.Fprintf(&body, "  %s: %s -> %s\n", strings.Join(changing, ", "), onOff(!want), onOff(want))
		}
		plan = append(plan, item)
	}
	fmt.Fprintf(&body, "\nScope: Temporary / Session %s (%s)\nRegistration: %s\n", interactive.CellText(session.Reference), interactive.CellText(session.ID), interactive.CellText(session.Generation))
	channel := "Unbound"
	if session.Binding != nil && session.Binding.ID != "" {
		channel = interactive.CellText(session.Binding.ID)
	}
	fmt.Fprintf(&body, "Channel: %s\n", channel)
	fmt.Fprintf(&body, "Affected agents: %d\nChanged permissions: %d\nAlready %s: %d\nSkipped: %d\n", len(ids), changed, onOff(want), already, excluded)
	if changed == 0 {
		if excluded > 0 {
			fmt.Fprint(c.out, body.String())
		}
		if already > 0 {
			fmt.Fprintf(c.out, "[ChannelTerm] All applicable permissions are already %s.\n", onOff(want))
		} else {
			fmt.Fprintln(c.out, "[ChannelTerm] No applicable permissions.")
		}
		return false, nil
	}
	if !want {
		body.WriteString("Revocation fences affected terminal work. Cleanup may still be running.\n")
	}
	body.WriteString("Access remains subject to admission, valves and control.\n")
	body.WriteString(p.Summary)
	c.review.cells = marks
	target := fmt.Sprintf("%d listed agents", len(ids))
	if cmd.ID != "" {
		target = interactive.CellText(byID[cmd.ID].Name) + " (" + cmd.ID + ")"
	}
	yes, err := c.confirmReview(ctx, ids, body.String(), verb+" listed terminal permissions for "+target+"? [Y/n]: ", true)
	if err != nil || !yes {
		return false, err
	}

	err = validateBulkSelection(ctx, endpoint, session, plan)
	succeeded, failed, unconfirmed := 0, 0, 0
	for _, item := range plan {
		if err != nil {
			break
		}
		if item.changes == 0 {
			continue
		}
		v := item.view
		q := grantSubject(session, item.agent.ID)
		q.Action, q.Operation, q.Lifetime = action, app.ReviewedTerminalOperation, "temporary"
		q.Generation, q.ExecutorID, q.Registration = v.Generation, v.ExecutorID, session.Generation
		q.ReviewedTerminal, q.ReviewedAgentRevision = item.old, item.agent.Revision
		if q.ChannelID != "" {
			q.Target = &v.Channel
		}
		result, writeErr := requestBusinessGrants(ctx, endpoint, q)
		if writeErr != nil {
			var rejection *grantRejection
			if errors.As(writeErr, &rejection) && rejection.status < 500 {
				failed = item.changes
			} else {
				unconfirmed = item.changes
			}
			err = fmt.Errorf("%s (%s): %w", item.agent.Name, item.agent.ID, writeErr)
			break
		}
		fmt.Fprintf(c.out, "[ChannelTerm] %s: %d changed; fenced terminal operations: %v\n", item.agent.ID, item.changes, result.FencedTerminal)
		succeeded += item.changes
	}
	if err != nil {
		fmt.Fprintf(c.out, "[ChannelTerm] Bulk update stopped: %s\n", interactive.CellText(err.Error()))
	}
	fmt.Fprintf(c.out, "Succeeded: %d | Failed: %d | Unconfirmed: %d | Not executed: %d | Skipped: %d\nRefreshing actual permissions...\n", succeeded, failed, unconfirmed, changed-succeeded-failed-unconfirmed, excluded)
	return true, nil
}

func validateBulkSelection(ctx context.Context, endpoint string, session mcpListedSession, plan []reviewedGrantRow) error {
	fresh, err := manageAgent(ctx, endpoint, app.AgentRequest{Action: "list"})
	if err != nil {
		return err
	}
	revisions := make(map[string]string, len(fresh.Agents))
	for _, agent := range fresh.Agents {
		revisions[agent.ID] = agent.Revision
	}
	for _, item := range plan {
		if rev, ok := revisions[item.agent.ID]; !ok || rev != item.agent.Revision {
			return fmt.Errorf("Agent %s changed; refresh and review", item.agent.ID)
		}
		if item.view.Generation == "" {
			continue
		}
		live, err := requestBusinessGrants(ctx, endpoint, grantSubject(session, item.agent.ID))
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(live, item.view) {
			return fmt.Errorf("permissions or grant subject changed for %s; refresh and review", item.agent.ID)
		}
	}
	return nil
}
