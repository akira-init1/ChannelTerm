package command

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
)

func publicHostLocation(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "Unknown"
	}
	u.User = nil
	u.RawQuery, u.Fragment = "", ""
	return interactive.CellText(u.String())
}

func (d *attachInputDispatcher) informationPage(c matrixConsole) error {
	source, ok := d.terminal.(interface{ menuAttachment() *mcpAttachSession })
	if !ok {
		if d.menuView != nil {
			fmt.Fprintf(c.out, "Private serial connection: %s\n", interactive.CellText(d.menuView.endpoint))
		}
		return nil
	}
	view := source.menuAttachment()
	for {
		row, err := view.reviewedRegistration(d.ctx)
		if err != nil {
			return err
		}
		host := "Shared"
		if d.menuView != nil && d.menuView.quitImpact != "" || view.temporaryHost {
			host = "Temporary"
		}
		channelID, profileID := "Unavailable", "None selected"
		if row.Binding != nil {
			channelID = row.Binding.ID
		}
		if d.menuView != nil && d.menuView.profileID != "" {
			profileID = d.menuView.profileID
		}
		p := interactive.Page{Title: "Session information", Scope: row.Reference, Property: true, Prompt: "ChannelTerm:info> ", Fields: []interactive.Field{{Label: "Channel"}, {Label: "Channel ID"}, {Label: "Profile ID"}, {Label: "Protocol"}, {Label: "Endpoint"}, {Label: "Session ID"}, {Label: "Registration"}, {Label: "Host"}}, Rows: []interactive.Row{{Cells: []string{bindingLabel(row), channelID, profileID, row.Transport, row.Endpoint, row.ID, row.Generation, host + " " + publicHostLocation(view.endpoint)}}}, Actions: append([]interactive.Field{{Key: "e", Label: "Recent events", Kind: interactive.ActionField}, {Key: "d", Label: "Save diagnostics", Kind: interactive.ActionField}, {Key: "i", Label: "Control details", Kind: interactive.ActionField}}, matrixNavigation()...)}
		if row.ProfileOrigin != "" {
			p.Fields = append(p.Fields, interactive.Field{Label: "Opening profile"})
			p.Rows[0].Cells = append(p.Rows[0].Cells, row.ProfileOrigin.ID())
		}
		if row.SerialWire != "" {
			p.Fields = append(p.Fields, interactive.Field{Label: "Baud/data/parity/stop/flow"})
			p.Rows[0].Cells = append(p.Rows[0].Cells, row.SerialWire)
		}
		refresh, err := c.interact(d.ctx, p, func(s interactive.Selection) (bool, error) {
			switch s.Key {
			case "i":
				return false, c.details(row.Control)
			case "e":
				events, err := view.readEvents(d.ctx, nil, 64)
				if err != nil {
					return false, err
				}
				return false, c.details(events.Events)
			case "d":
				path, err := c.prompt(d.ctx, "New local ZIP path (empty cancels): ")
				if err != nil || path == "" {
					return false, err
				}
				yes, err := c.confirm(d.ctx, "Export diagnostics without raw terminal contents for "+interactive.CellText(row.Reference)+"? [y/N] ")
				if err != nil || !yes {
					return false, err
				}
				return false, downloadDiagnostic(d.ctx, view.client, row.Reference, "", normalizeShortcutLocalPath(path), false, c.out)
			}
			return false, errors.New("unknown information action")
		})
		if err != nil || !refresh {
			return err
		}
	}
}

// connectionBanner reads only the exact live registration. An unavailable
// inventory does not invalidate an attachment that the Host already accepted.
func (s *mcpAttachSession) connectionBanner(ctx context.Context, owner bool) string {
	host := "Shared"
	if owner || s.temporaryHost {
		host = "Temporary"
	}
	target := interactive.CellText(s.reference)
	if row, err := s.reviewedRegistration(ctx); err == nil {
		target = bindingLabel(row) + " | " + interactive.CellText(row.Endpoint) + " | " + interactive.CellText(row.Reference)
	}
	return fmt.Sprintf("[ChannelTerm] %s | Host: %s (%s)\r\n[ChannelTerm] Ctrl+] Menu\r\n", target, host, publicHostLocation(s.endpoint))
}
