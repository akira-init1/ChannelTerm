package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func currentChannelRequest(ctx context.Context, endpoint string, q app.CurrentChannelRequest) (app.CurrentChannelView, error) {
	var v app.CurrentChannelView
	response, err := channelManagementRequest(ctx, endpoint, guiapi.CurrentChannelPath, q)
	if err != nil {
		return v, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return v, fmt.Errorf("Host rejected Channel %s (HTTP %d). Refresh and check the registration, name and management access", q.Action, response.StatusCode)
	}
	decoder := json.NewDecoder(response.Body)
	if decoder.Decode(&v) != nil || decoder.Decode(new(any)) != io.EOF || v.Generation != q.Generation {
		return v, errors.New("invalid Channel receipt; refresh to check the actual result")
	}
	return v, nil
}

func channelAction(key, label string) interactive.Field {
	return interactive.Field{Key: key, Label: label, Kind: interactive.ActionField}
}

// channelOperator binds management reads and writes to this attachment's authenticated Host.
func (s *mcpAttachSession) channelOperator(ctx context.Context) (context.Context, bool) {
	client, ok := s.client.(*instanceMCPClient)
	if !ok || client.management == nil {
		return ctx, false
	}
	return context.WithValue(ctx, attachedManagementKey{}, client.management), true
}

func channelInspection(row mcpListedSession) app.CurrentChannelRequest {
	return app.CurrentChannelRequest{Action: "inspect", SessionID: row.ID, Generation: row.Generation, Reference: row.Reference}
}

func (d *attachInputDispatcher) currentChannelPage(c matrixConsole) error {
	return c.browse(d.ctx, func(c matrixConsole) (bool, error) {
		p := interactive.Page{Title: "Current Channel", Prompt: "ChannelTerm:channel:current> ", Actions: matrixNavigation(), EmptyMessage: "Private connection. Channel management requires a verified shared Session."}
		source, ok := d.terminal.(interface{ menuAttachment() *mcpAttachSession })
		var q app.CurrentChannelRequest
		var endpoint, deviceEndpoint string
		var current *config.SavedChannel
		ctx := d.ctx
		if ok {
			view := source.menuAttachment()
			row, err := view.reviewedRegistration(ctx)
			if err != nil {
				return false, err
			}
			endpoint, deviceEndpoint = view.endpoint, row.Endpoint
			p.Scope = "Endpoint: " + row.Endpoint + " | Session: " + row.Reference
			p.Property = true
			profile := "None selected"
			if row.ProfileOrigin != "" {
				profile = row.ProfileOrigin.ID()
			}
			p.Fields = []interactive.Field{{Label: "Channel"}, {Label: "Profile"}, {Label: "Protocol"}, {Label: "Endpoint"}, {Label: "Session"}}
			p.Rows = []interactive.Row{{Cells: []string{bindingLabel(row), profile, row.Transport, row.Endpoint, row.Reference}}}
			p.Summary = "Read-only. This Host's unrestricted operator credential is required."
			var allowed bool
			ctx, allowed = view.channelOperator(ctx)
			if allowed {
				q = channelInspection(row)
				state, err := currentChannelRequest(ctx, endpoint, q)
				if err != nil {
					return false, err
				}
				current = state.Current
				p.Actions = append([]interactive.Field{channelAction("l", "Channel catalog"), channelAction("i", "Details")}, p.Actions...)
				if current == nil {
					p.Rows[0].Cells[0] = "Unbound"
					p.Summary = "This Session is not bound to a saved Channel."
					p.Actions = append([]interactive.Field{channelAction("b", "Bind existing")}, p.Actions...)
					if row.Transport == "serial" {
						p.Actions = append([]interactive.Field{channelAction("n", "Create and bind")}, p.Actions...)
					} else {
						p.Summary += " SSH binding requires a matching saved host key pin."
					}
				} else {
					p.Fields[0] = interactive.Field{Key: "n", Label: "Name", Kind: interactive.Value, ExampleValue: "DebugBoard"}
					p.Rows[0].Cells[0] = current.Name
					p.Summary = "Binding: Verified"
				}
			}
		}
		refresh, err := c.interact(ctx, p, func(c matrixConsole, s interactive.Selection) (bool, error) {
			switch s.Key {
			case "i":
				return false, c.details(struct {
					Reference, SessionID, Generation string
					Channel                          *config.SavedChannel
				}{q.Reference, q.SessionID, q.Generation, current})
			case "b", "l":
				return true, channelCatalogPage(ctx, c, endpoint, q, s.Key == "b")
			case "n":
				if current == nil {
					return true, createChannelDraft(ctx, c.withParent(), endpoint, q, deviceEndpoint)
				}
				return renameCurrentChannel(ctx, c, endpoint, q, current, s.Value)
			}
			return false, errors.New("unknown Channel action")
		})
		return refresh, err
	})
}

func createChannelDraft(ctx context.Context, c matrixConsole, endpoint string, q app.CurrentChannelRequest, deviceEndpoint string) error {
	name := ""
	for {
		p := interactive.Page{Title: "Create Channel", Scope: "Endpoint: " + deviceEndpoint + " | Session: " + q.Reference, Prompt: "ChannelTerm:channel:create> ", EscapeLabel: "Cancel", Property: true, Form: true, Fields: []interactive.Field{{Key: "n", Label: "Name", Kind: interactive.Value, ExampleValue: "DebugBoard"}, {Label: "Protocol"}, {Label: "Endpoint"}, {Label: "Session"}}, Rows: []interactive.Row{{Cells: []string{name, "Serial", deviceEndpoint, q.Reference}}}, Actions: []interactive.Field{channelAction("a", "Create and bind"), channelAction("?", "Help")}}
		finished := false
		refresh, err := c.interact(ctx, p, func(c matrixConsole, s interactive.Selection) (bool, error) {
			if s.Key == "n" {
				if s.Value != "" {
					if err := config.ValidateChannelName(s.Value); err != nil {
						return false, &fieldValueError{err}
					}
				}
				name = s.Value
				return true, nil
			}
			if name == "" {
				return false, errors.New("enter a Channel name first")
			}
			var err error
			finished, err = createAndBindCurrentChannel(ctx, c, endpoint, q, deviceEndpoint, name, false)
			return finished, err
		})
		if err != nil || !refresh || finished {
			return err
		}
	}
}

func channelCatalogPage(ctx context.Context, c matrixConsole, endpoint string, q app.CurrentChannelRequest, bind bool) error {
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		q.Action = "catalog"
		p := interactive.Page{Title: "Channel Catalog", Scope: "Executing Host | Session: " + q.Reference, Prompt: "ChannelTerm:channel:catalog> ", Fields: []interactive.Field{{Label: "Channel"}, {Label: "Backend"}, {Label: "Target"}}, RowDefault: "inspect", Actions: matrixNavigation(), EmptyMessage: "No saved Channels on this Host."}
		if bind {
			q.Action = "candidates"
			p.Title = "Bind Existing Channel"
			p.Prompt = "ChannelTerm:channel:bind> "
			p.RowDefault = "review and bind"
			p.EmptyMessage = "No matching saved Channel for this registration."
			p.Fields = append(p.Fields, interactive.Field{Label: "Status"})
		}
		v, err := currentChannelRequest(ctx, endpoint, q)
		if err != nil {
			return false, err
		}
		rows := make(map[string]config.SavedChannel, len(v.Channels))
		for _, s := range v.Channels {
			cells := []string{s.Name, s.Backend, s.Endpoint}
			if bind {
				cells = append(cells, "Candidate")
			}
			p.Rows = append(p.Rows, interactive.Row{ID: s.ID, Cells: cells})
			rows[s.ID] = s
		}
		finished := false
		refresh, err := c.interact(ctx, p, func(c matrixConsole, s interactive.Selection) (bool, error) {
			target, ok := rows[s.ID]
			if !ok {
				return false, errors.New("select a displayed Channel")
			}
			if !bind {
				return false, c.details(target)
			}
			q.Action, q.Expected = "bind", &target
			var err error
			finished, err = submitCurrentChannel(ctx, c, endpoint, q, fmt.Sprintf("Bind %s (%s) to %s?", target.Name, target.ID, q.Reference))
			return finished, err
		})
		if finished {
			return false, err
		}
		return refresh, err
	})
}

func renameCurrentChannel(ctx context.Context, c matrixConsole, endpoint string, q app.CurrentChannelRequest, current *config.SavedChannel, name string) (bool, error) {
	if err := config.ValidateChannelName(name); err != nil {
		return false, &fieldValueError{err}
	}
	q.Action, q.Expected, q.Name = "rename", current, name
	return submitCurrentChannel(ctx, c, endpoint, q, fmt.Sprintf("Rename %s to %s?", current.Name, name))
}

func createAndBindCurrentChannel(ctx context.Context, c matrixConsole, endpoint string, q app.CurrentChannelRequest, port, name string, defaultYes bool) (bool, error) {
	if err := config.ValidateChannelName(name); err != nil {
		return false, &fieldValueError{err}
	}
	// A nickname can guide the operator to the candidate list, never select a binding.
	q.Action = "catalog"
	catalog, err := currentChannelRequest(ctx, endpoint, q)
	if err != nil {
		return false, err
	}
	if catalog.Current != nil {
		return false, errors.New("Channel binding changed; refresh and review")
	}
	for _, saved := range catalog.Channels {
		if saved.Name == name {
			return false, errors.New("Channel name already exists. In Channel management choose Bind existing to review verified candidates")
		}
	}
	body := fmt.Sprintf("Create and bind Channel\n\n  Channel:  %s\n  Protocol: Serial\n  Endpoint: %s\n  Session:  %s", interactive.CellText(name), interactive.CellText(port), interactive.CellText(q.Reference))
	question := "Create and bind this Channel? [y/N] "
	if defaultYes {
		question = "Create and bind this Channel? [Y/n]: "
	}
	yes, err := c.confirmReview(ctx, nil, body, question, defaultYes)
	if err != nil || !yes {
		return false, err
	}
	q.Name, q.Action = name, "create"
	return applyCurrentChannel(ctx, c, endpoint, q)
}

func submitCurrentChannel(ctx context.Context, c matrixConsole, endpoint string, q app.CurrentChannelRequest, prompt string) (bool, error) {
	yes, err := c.confirmAction(ctx, interactive.CellText(prompt)+" [y/N] ")
	if err != nil || !yes {
		return false, err
	}
	return applyCurrentChannel(ctx, c, endpoint, q)
}

func applyCurrentChannel(ctx context.Context, c matrixConsole, endpoint string, q app.CurrentChannelRequest) (bool, error) {
	v, err := currentChannelRequest(ctx, endpoint, q)
	if err != nil {
		if q.Action == "create" {
			return false, fmt.Errorf("%w. If the name already exists, use Bind existing in Channel management", err)
		}
		return false, err
	}
	if q.Action == "create" {
		if v.Created == nil {
			return false, errors.New("missing creation receipt; refresh before retrying")
		}
		if v.BindingFailed {
			fmt.Fprintf(c.out, "[ChannelTerm] Channel created (%s); binding failed. Refresh to review existing candidates.\n", interactive.CellText(v.Created.ID))
			return true, nil
		}
		if v.Current == nil || v.Current.ID != v.Created.ID {
			fmt.Fprintf(c.out, "[ChannelTerm] Channel created (%s); binding unconfirmed. Refresh and review before binding.\n", interactive.CellText(v.Created.ID))
			return true, nil
		}
		fmt.Fprintln(c.out, "[ChannelTerm] Channel created and bound.")
	} else if v.Current == nil || v.Current.ID != q.Expected.ID {
		return false, errors.New("current binding could not be confirmed; refresh before retrying")
	} else if q.Action == "rename" {
		if v.Current.Name != q.Name {
			return false, errors.New("Channel name changed; refresh and review")
		}
		fmt.Fprintf(c.out, "[ChannelTerm] Channel renamed: %s -> %s.\n", interactive.CellText(q.Expected.Name), interactive.CellText(v.Current.Name))
	} else {
		fmt.Fprintln(c.out, "[ChannelTerm] Channel bound.")
	}
	return true, nil
}
