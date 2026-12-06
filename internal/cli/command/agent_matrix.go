package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func runAgentList(ctx context.Context, args []string, input io.Reader, out io.Writer) error {
	flags := flag.NewFlagSet("agent list", flag.ContinueOnError)
	flags.SetOutput(out)
	endpoint := flags.String("endpoint", "", "target Host MCP URL (HTTPS or loopback HTTP)")
	plain := flags.Bool("plain", false, "print one text table")
	raw := flags.Bool("json", false, "print Agent registration metadata and write admission as JSON")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *plain && *raw {
		return errors.New("agent list accepts --endpoint and one output mode")
	}
	c := standaloneMatrix(input, out, *raw || *plain)
	if *raw || c.prompt == nil && !*plain {
		rows, err := manageAgent(ctx, *endpoint, app.AgentRequest{Action: "list"})
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(rows)
	}
	return showAgentList(ctx, c, *endpoint)
}

func showAgentList(ctx context.Context, c matrixConsole, endpoint string) error {
	scope := "Scope: Local Agent registry"
	if endpoint != "" {
		scope = "Host: " + hostAuthority(endpoint)
	}
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		result, err := manageAgent(ctx, endpoint, app.AgentRequest{Action: "list"})
		if err != nil {
			return false, err
		}
		page := interactive.Page{Title: "Agents", Scope: scope, Prompt: "ChannelTerm:agent> ",
			EmptyMessage: "No registered Agents. Use Add to register an Agent on this Host.",
			Fields:       []interactive.Field{{Key: "n", Label: "Name", Kind: interactive.Value, ExampleValue: "Lab-Agent"}, {Label: "Product"}, {Label: "Credential"}, {Key: "w", Label: "Write admission", Kind: interactive.Boolean, Sensitive: true, ConfirmTarget: true}},
			RowActions:   []interactive.Field{{Key: "i", Label: "Details", Kind: interactive.ActionField}, {Key: "h", Label: "Activity", Kind: interactive.ActionField}, {Key: "k", Label: "Rotate credential", Sensitive: true, Kind: interactive.ActionField}, {Key: "v", Label: "Revoke credential", Sensitive: true, Kind: interactive.ActionField}, {Key: "d", Label: "Remove", Sensitive: true, Kind: interactive.ActionField}},
			Actions:      append([]interactive.Field{{Key: "a", Label: "Add", Sensitive: true, Kind: interactive.ActionField}}, matrixNavigation()...)}
		for _, row := range result.Agents {
			state := "OFF"
			if row.Status != "active" {
				state = "N/A"
			} else if row.WriteAllowed {
				state = "ON"
			}
			item := interactive.Row{ID: row.ID, Cells: []string{row.Name, row.Type, row.Status, state}}
			if row.Status != "active" {
				item.Unavailable = []string{"w"}
			}
			if row.Revision == "" {
				item.Unavailable = []string{"n", "w", "k", "v", "d"}
			}
			page.Rows = append(page.Rows, item)
		}
		refresh, err := c.interact(ctx, page, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
			if cmd.Key == "a" {
				name, err := c.prompt(ctx, "Agent name: ")
				if err != nil || name == "" {
					return false, err
				}
				product, err := c.prompt(ctx, "Agent product [private]: ")
				if err != nil {
					return false, err
				}
				if product == "" {
					product = "private"
				}
				return issueFromAgentPage(ctx, c, endpoint, app.AgentRequest{Action: "add", Name: name, Product: product}, "Create "+interactive.CellText(name))
			}
			for _, row := range result.Agents {
				if row.ID == cmd.ID {
					return changeAgentFromPage(ctx, c, endpoint, row, cmd)
				}
			}
			return false, errors.New("Agent registration changed; refresh the list")
		})
		return refresh, err
	})
}

func issueFromAgentPage(ctx context.Context, c matrixConsole, endpoint string, q app.AgentRequest, action string) (bool, error) {
	file, err := c.prompt(ctx, "New private credential file: ")
	if err != nil || file == "" {
		return false, err
	}
	yes, err := c.confirmAction(ctx, action+" and deliver the credential to "+interactive.CellText(file)+"? [y/N] ")
	if err != nil || !yes {
		return false, err
	}
	return true, writeAgentOperation(ctx, endpoint, q, file, c.out)
}

func changeAgentFromPage(ctx context.Context, c matrixConsole, endpoint string, row config.AgentPermission, cmd interactive.Selection) (bool, error) {
	label := interactive.CellText(row.Name) + " (" + row.ID + ")"
	if cmd.Key == "i" {
		return false, c.details(row)
	}
	if cmd.Key == "h" {
		args := []string{"--agent", row.ID}
		if endpoint != "" {
			args = append(args, "--endpoint", endpoint)
		}
		return false, runAgentActivity(ctx, args, c.out)
	}
	if row.Revision == "" {
		return false, errors.New("Host did not provide a review revision; this registration is read-only here")
	}
	q := app.AgentRequest{ID: row.ID, Revision: row.Revision}
	var impact string
	switch cmd.Key {
	case "n":
		if err := config.ValidateAgentDisplayName(cmd.Value); err != nil {
			return false, &fieldValueError{err}
		}
		q.Action, q.Name = "rename", cmd.Value
	case "w":
		if row.Status != "active" {
			return false, errors.New("write admission requires an active credential")
		}
		enable := cmd.Value == "true"
		if enable == row.WriteAllowed {
			return false, nil
		}
		q.Action = "revoke_write"
		impact = "Disable credential write admission for "
		if enable {
			q.Action = "grant_write"
			impact = "Enable credential write admission, subject to separate resource grants, for "
		}
	case "k":
		q.Action = "rotate"
		return issueFromAgentPage(ctx, c, endpoint, q, "Replace the credential of "+label)
	case "v":
		q.Action = "revoke"
		impact = "Revoke the current credential of "
	case "d":
		q.Action = "remove"
		impact = "Remove the registration and retire the current credential of "
	default:
		return false, errors.New("unknown Agent action")
	}
	if impact != "" {
		yes, err := c.confirmAction(ctx, impact+label+"? [y/N] ")
		if err != nil || !yes {
			return false, err
		}
	}
	return true, writeAgentOperation(ctx, endpoint, q, "", c.out)
}
