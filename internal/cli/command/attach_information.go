package command

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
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
		endpoint := "Unknown"
		if d.menuView != nil {
			endpoint = d.menuView.endpoint
		}
		page := interactive.Page{Title: "Current Connection", Prompt: "ChannelTerm:current> ", Property: true, Scope: "Scope: Current attachment", Summary: "Channel naming requires a shared Host registration.", Fields: []interactive.Field{{Label: "Protocol"}, {Label: "Endpoint"}, {Label: "Host"}}, Rows: []interactive.Row{{Cells: []string{"Serial", endpoint, "Private"}}}, Actions: append([]interactive.Field{channelAction("c", "Channel management")}, matrixNavigation()...)}
		if d.menuView != nil && d.menuView.profileID != "" {
			page.Actions = append(page.Actions, channelAction("p", "Edit profile"))
		}
		for {
			back, err := c.interact(d.ctx, page, func(c matrixConsole, s interactive.Selection) (bool, error) {
				if s.Key == "c" {
					return true, d.currentChannelPage(c)
				}
				path, err := d.configurationPath()
				if err != nil {
					return false, err
				}
				return true, d.menuView.editProfile(d.ctx, c, path)
			})
			if !back || err != nil {
				return err
			}
		}
	}
	view := source.menuAttachment()
	var inspectedBefore bool
	return c.browse(d.ctx, func(c matrixConsole) (bool, error) {
		row, err := view.reviewedRegistration(d.ctx)
		if err != nil {
			return false, err
		}
		host := "Shared"
		if d.menuView != nil && d.menuView.quitImpact != "" || view.temporaryHost {
			host = "Temporary"
		}
		channelID, profileID := "Unavailable", "None selected"
		if row.Binding != nil && row.Binding.ID != "" {
			channelID = row.Binding.ID
		}
		if d.menuView != nil && d.menuView.profileID != "" {
			profileID = d.menuView.profileID
		}
		p := interactive.Page{Title: "Current Connection", Scope: row.Reference, Property: true, Prompt: "ChannelTerm:current> ", Fields: []interactive.Field{{Label: "Channel"}, {Label: "Channel ID"}, {Label: "Profile ID"}, {Label: "Protocol"}, {Label: "Endpoint"}, {Label: "Session ID"}, {Label: "Registration"}, {Label: "Host"}, {Label: "MCP endpoint"}}, Rows: []interactive.Row{{Cells: []string{bindingLabel(row), channelID, profileID, row.Transport, row.Endpoint, row.ID, row.Generation, host, publicHostLocation(view.endpoint)}}}, Actions: append([]interactive.Field{channelAction("c", "Channel management"), {Key: "e", Label: "Recent events", Kind: interactive.ActionField}, {Key: "d", Label: "Save diagnostics", Kind: interactive.ActionField}, {Key: "i", Label: "Control details", Kind: interactive.ActionField}}, matrixNavigation()...)}
		operator, allowed := view.channelOperator(d.ctx)
		q := channelInspection(row)
		var inspected app.CurrentChannelView
		if !allowed {
			p.Summary = "Channel is read-only. Naming requires this Host's unrestricted operator credential."
		} else {
			inspected, err = currentChannelRequest(operator, view.endpoint, q)
			if err != nil {
				if inspectedBefore {
					return false, err
				}
				p.Summary = "Cannot verify Channel management access or binding. Use c to inspect or r to refresh. " + interactive.CellText(err.Error())
			} else {
				inspectedBefore = true
				p.Rows[0].Cells[0], p.Rows[0].Cells[1] = "Unbound", "Unavailable"
				if inspected.Current != nil {
					p.Rows[0].Cells[0], p.Rows[0].Cells[1] = inspected.Current.Name, inspected.Current.ID
				}
				switch {
				case inspected.Current != nil || row.Transport == "serial" && row.Endpoint != "":
					p.Fields[0] = interactive.Field{Key: "n", Label: "Channel", Kind: interactive.Value, ExampleValue: "IMX6ULL"}
				case row.Transport == "ssh":
					p.Summary = "SSH requires a saved Channel with a matching host key pin. Choose c, then Bind existing."
				default:
					p.Summary = "Direct Channel creation requires a verified serial endpoint. Choose c for Channel management."
				}
			}
		}
		if d.menuView != nil && d.menuView.profileID != "" {
			p.Actions = append(p.Actions, channelAction("p", "Edit profile"))
		}
		if row.ProfileOrigin != "" {
			p.Fields = append(p.Fields, interactive.Field{Label: "Opening profile"})
			p.Rows[0].Cells = append(p.Rows[0].Cells, row.ProfileOrigin.ID())
		}
		if row.Control != nil {
			p.Fields = append(p.Fields, interactive.Field{Label: "Control"}, interactive.Field{Label: "Human input allowed"})
			p.Rows[0].Cells = append(p.Rows[0].Cells, row.Control.State, onOff(row.Control.Writable))
		}
		if row.SerialWire != "" {
			p.Fields = append(p.Fields, interactive.Field{Label: "Baud/data/parity/stop/flow"})
			p.Rows[0].Cells = append(p.Rows[0].Cells, row.SerialWire)
		}
		refresh, err := c.interact(d.ctx, p, func(c matrixConsole, s interactive.Selection) (bool, error) {
			switch s.Key {
			case "n":
				if inspected.Current != nil {
					return renameCurrentChannel(operator, c, view.endpoint, q, inspected.Current, s.Value)
				}
				return createAndBindCurrentChannel(operator, c, view.endpoint, q, row.Endpoint, s.Value, true)
			case "p":
				path, err := d.configurationPath()
				if err != nil {
					return false, err
				}
				return true, d.menuView.editProfile(d.ctx, c, path)
			case "c":
				return true, d.currentChannelPage(c)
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
				yes, err := c.confirmAction(d.ctx, "Export diagnostics without raw terminal contents for "+interactive.CellText(row.Reference)+"? [y/N] ")
				if err != nil || !yes {
					return false, err
				}
				return false, downloadDiagnostic(d.ctx, view.client, row.Reference, "", normalizeShortcutLocalPath(path), false, c.out)
			}
			return false, errors.New("unknown information action")
		})
		return refresh, err
	})
}

// connectionBanner reads only the exact live registration. An unavailable
// inventory does not invalidate an attachment that the Host already accepted.
func (s *mcpAttachSession) connectionBanner(ctx context.Context, owner bool) string {
	host := "Existing local Host"
	if !isLocalMCPEndpoint(s.endpoint) {
		host = "Existing Host"
	}
	impact := "Quitting detaches this terminal; Host retention policy still applies."
	if owner {
		host = "Temporary"
		impact = "Closing the owner attachment stops this Host and its shared sessions.\r\nAfter closing this Host, start a persistent Host with:\r\n  cterm mcp --transport http"
	} else if s.temporaryHost {
		host = "Temporary"
		impact = "Quitting detaches this terminal. Closing the owner stops this Host and its shared sessions."
	}
	if s.endpoint != defaultMCPEndpoint {
		host += " (" + hostAuthority(s.endpoint) + ")"
	}
	channel, target := "Unknown", "Unknown"
	if row, err := s.reviewedRegistration(ctx); err == nil {
		channel, target = bindingLabel(row), interactive.CellText(row.Endpoint)
		if row.SerialWire != "" {
			target += " @ " + serialBannerSettings(row.SerialWire)
		}
	}
	return fmt.Sprintf("[ChannelTerm] Connected\r\n\r\n  Channel:    %s\r\n  Endpoint:   %s\r\n  Session:    %s\r\n  Host:       %s\r\n\r\n%s\r\nPress Ctrl+] to open the menu.\r\n", channel, target, interactive.CellText(s.reference), host, impact)
}

func hostAuthority(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "Unknown"
	}
	return interactive.CellText(u.Host + u.EscapedPath())
}

// serialBannerSettings abbreviates only the known Host wire tuple. Preserve
// unfamiliar values for diagnosis rather than inferring a physical setting.
func serialBannerSettings(wire string) string {
	parts := strings.Split(wire, "/")
	if len(parts) != 5 {
		return interactive.CellText(wire)
	}
	parity := map[string]string{"none": "N", "even": "E", "odd": "O", "mark": "M", "space": "S"}[parts[2]]
	if parity == "" {
		return interactive.CellText(wire)
	}
	flow := ""
	if parts[4] != "none" {
		flow = ", flow " + parts[4]
	}
	return interactive.CellText(fmt.Sprintf("%s (%s%s%s%s)", parts[0], parts[1], parity, parts[3], flow))
}
