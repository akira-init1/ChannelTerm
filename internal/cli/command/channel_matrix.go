package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func runChannelList(ctx context.Context, args []string, input io.Reader, out io.Writer, catalog config.ChannelCatalog) error {
	flags := flag.NewFlagSet("channel list", flag.ContinueOnError)
	flags.SetOutput(out)
	plain := flags.Bool("plain", false, "print the catalog as a table")
	asJSON := flags.Bool("json", false, "print the local catalog as JSON")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *plain && *asJSON {
		return errors.New("channel list accepts --plain or --json")
	}
	c := standaloneMatrix(input, out, *plain || *asJSON)
	// Scripts already consume the catalog array on stdout, without a Host.
	if *asJSON || c.prompt == nil && !*plain {
		rows, err := catalog.List()
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(rows)
	}
	return showChannelList(ctx, c, catalog, readChannelStates)
}

// Use only the selected Host's discovery projection. In particular a serial
// port or a display label is insufficient evidence that a resource is bound.
func readChannelStates(ctx context.Context) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	client, _, err := connectMCPClient(ctx, defaultMCPEndpoint)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	var result struct{ Channels []app.ChannelInfo }
	if err := callMCPTool(ctx, client, "channel_list", map[string]any{}, &result); err != nil {
		return nil, err
	}
	states := make(map[string]string, len(result.Channels))
	for _, row := range result.Channels {
		states[row.ID] = row.State
	}
	return states, nil
}

func channelTarget(row config.SavedChannel) string {
	if row.Backend != "ssh" {
		return row.Endpoint
	}
	user, host, _ := strings.Cut(row.Endpoint, "@")
	return user + "@" + net.JoinHostPort(host, strconv.Itoa(row.SSHPort))
}

func showChannelList(ctx context.Context, c matrixConsole, catalog config.ChannelCatalog, readStates func(context.Context) (map[string]string, error)) error {
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		rows, err := catalog.List()
		if err != nil {
			return false, err
		}
		page := interactive.Page{Title: "Saved Channels", Scope: "Local catalog", Prompt: "ChannelTerm:channel> ",
			EmptyMessage: "No saved Channels. Use Add to define a Channel in the local catalog.",
			Fields:       []interactive.Field{{Key: "n", Label: "Name", Kind: interactive.Value}, {Label: "Backend"}, {Label: "Target"}, {Label: "Host binding"}},
			RowActions:   []interactive.Field{{Key: "e", Label: "Edit linked profile", Kind: interactive.ActionField}, {Key: "b", Label: "Bind", Sensitive: true, Kind: interactive.ActionField}, {Key: "d", Label: "Retire", Sensitive: true, Kind: interactive.ActionField}, {Key: "i", Label: "Details", Kind: interactive.ActionField}},
			Actions:      append([]interactive.Field{{Key: "a", Label: "Add", Kind: interactive.ActionField}}, matrixNavigation()...)}
		var states map[string]string
		if len(rows) > 0 {
			states, err = readStates(ctx)
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			if err != nil {
				fmt.Fprintf(c.out, "Host binding unavailable: %s\n", interactive.CellText(err.Error()))
			}
		}
		for _, row := range rows {
			state := states[row.ID]
			if state == "" {
				state = "Unknown"
			}
			page.Rows = append(page.Rows, interactive.Row{ID: row.ID, Cells: []string{row.Name, row.Backend, channelTarget(row), state}})
		}
		refresh, err := c.interact(ctx, page, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
			if cmd.Key == "a" {
				return addChannelFromPage(ctx, c, catalog)
			}
			for _, row := range rows {
				if row.ID != cmd.ID {
					continue
				}
				switch cmd.Key {
				case "i":
					return false, c.details(row)
				case "n":
					if err := config.ValidateChannelName(cmd.Value); err != nil {
						return false, &fieldValueError{err}
					}
					return true, catalog.RenameReviewed(ctx, row, cmd.Value)
				case "d":
					yes, err := c.confirmAction(ctx, fmt.Sprintf("Retire %s (%s) and remove its discovery entries? Its name stays reserved and live Sessions remain open. [y/N] ", interactive.CellText(row.Name), row.ID))
					if err != nil || !yes {
						return false, err
					}
					return true, catalog.RemoveReviewed(ctx, row)
				case "b":
					return bindFromChannelPage(ctx, c, catalog, row)
				case "e":
					return editLinkedChannelProfile(ctx, c, row)
				}
			}
			return false, errors.New("Channel selection unavailable; refresh the list")
		})
		return refresh, err
	})
}

func addChannelFromPage(ctx context.Context, c matrixConsole, catalog config.ChannelCatalog) (bool, error) {
	var values [3]string
	for i, label := range []string{"Channel name: ", "Backend (serial or ssh): ", "Target (port or USER@HOST): "} {
		v, err := c.prompt(ctx, label)
		if err != nil || v == "" {
			return false, err
		}
		values[i] = v
	}
	port := 0
	if values[1] == "ssh" {
		v, err := c.prompt(ctx, "SSH port [22]: ")
		if err != nil {
			return false, err
		}
		if v != "" {
			port, err = strconv.Atoi(v)
			if err != nil || port < 1 || port > 65535 {
				return false, errors.New("SSH port must be 1..65535")
			}
		}
	}
	_, err := catalog.Create(ctx, values[0], values[1], values[2], port)
	return err == nil, err
}

func bindFromChannelPage(ctx context.Context, c matrixConsole, catalog config.ChannelCatalog, row config.SavedChannel) (bool, error) {
	rows, err := listMCPSessions(ctx, defaultMCPEndpoint)
	if err != nil {
		return false, err
	}
	p := sessionListPage(rows)
	p.Title = "Bind " + row.Name
	p.RowDefault = "select registration"
	p.RowActions = nil
	p.Actions = matrixNavigation()
	bound := false
	refresh, err := c.interact(ctx, p, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
		for _, s := range rows {
			if s.Generation == "" || s.Generation != cmd.ID || s.State != "open" {
				continue
			}
			yes, err := c.confirmAction(ctx, fmt.Sprintf("Bind %s to verified %s (%s, %s)? [y/N] ", row.ID, interactive.CellText(s.Reference), interactive.CellText(s.Endpoint), interactive.CellText(s.Generation)))
			if err != nil || !yes {
				return false, err
			}
			current, err := catalog.ByID(row.ID)
			if err != nil {
				return false, err
			}
			if current != row {
				return false, errors.New("Channel definition changed; return and refresh")
			}
			err = bindChannel(ctx, "", row.ID, s.ID, s.Generation)
			bound = err == nil
			return bound, err
		}
		return false, errSessionListChanged
	})
	return bound || refresh, err
}

func editLinkedChannelProfile(ctx context.Context, c matrixConsole, row config.SavedChannel) (bool, error) {
	path, err := config.DefaultPath()
	if err != nil {
		return false, err
	}
	d, err := config.ReadDefaults(path)
	if err != nil {
		return false, err
	}
	fmt.Fprintln(c.out, "Editing saved parameters for the next connection. The Channel identity, SSH trust and running connection are separate.")
	if row.Backend == "serial" {
		return chooseLinkedProfile(ctx, c, d, row.ID, config.SerialStore(path), func(p config.SerialConnection) config.ProfileHeader { return p.ProfileHeader })
	}
	return chooseLinkedProfile(ctx, c, d, row.ID, config.SSHStore(path), func(p config.SSHConnection) config.ProfileHeader { return p.ProfileHeader })
}

func chooseLinkedProfile[T config.SerialConnection | config.SSHConnection](ctx context.Context, c matrixConsole, d config.UserDefaults, id string, store config.ProfileStore[T], header func(T) config.ProfileHeader) (bool, error) {
	rows, err := store.List()
	if err != nil {
		return false, err
	}
	p := interactive.Page{Title: "Linked profiles", Scope: id, Prompt: "ChannelTerm:channel:profiles> ", Fields: []interactive.Field{{Label: "Name"}, {Label: "Profile ID"}}, RowDefault: "edit", Actions: matrixNavigation()}
	for _, v := range rows.Connections {
		h := header(v)
		if h.ChannelID == id {
			p.Rows = append(p.Rows, interactive.Row{ID: h.ID, Cells: []string{h.Name, h.ID}})
		}
	}
	switch len(p.Rows) {
	case 0:
		return false, errors.New("no explicitly linked profile; create or select a profile in the protocol list")
	case 1:
		return profileForm(ctx, c, d, rows, store, p.Rows[0].ID)
	default:
		return c.interact(ctx, p, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
			return profileForm(ctx, c, d, rows, store, cmd.ID)
		})
	}
}
