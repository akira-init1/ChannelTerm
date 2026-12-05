package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

var errSessionListChanged = errors.New("Session registration changed; refresh the list and review the target again")

func sameSessionRegistration(want mcpListedSession, live []mcpListedSession) bool {
	for _, row := range live {
		if want.Generation != "" && row.Generation == want.Generation && row.ID == want.ID && row.Reference == want.Reference && row.State == "open" {
			return true
		}
	}
	return false
}

func sessionListPage(endpoint string, rows []mcpListedSession) interactive.Page {
	p := interactive.Page{Title: "Sessions", Scope: endpoint, Prompt: "ChannelTerm:session> ", RowDefault: "attach",
		Fields:     []interactive.Field{{Label: "Label"}, {Label: "Endpoint"}, {Label: "Session"}, {Label: "State"}},
		RowActions: []interactive.Field{{Key: "i", Label: "Details", Kind: interactive.ActionField}, {Key: "x", Label: "Release", Kind: interactive.ActionField}},
		Actions:    append([]interactive.Field{{Key: "xa", Label: "Release all", Kind: interactive.ActionField}}, matrixNavigation()...)}
	for _, row := range rows {
		p.Rows = append(p.Rows, interactive.Row{ID: row.Generation, Cells: []string{row.Label, row.Endpoint, row.Reference, row.State}})
	}
	return p
}

func runSessionList(ctx context.Context, args []string, input io.Reader, out io.Writer) error {
	flags := flag.NewFlagSet("session list", flag.ContinueOnError)
	flags.SetOutput(out)
	endpoint := flags.String("endpoint", defaultMCPEndpoint, "existing Host endpoint")
	plain := flags.Bool("plain", false, "print one text snapshot")
	jsonMode := flags.Bool("json", false, "print one JSON snapshot")
	flags.Usage = func() { fmt.Fprintln(out, "Usage: channelterm session list [--endpoint URL] [--plain | --json]") }
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *plain && *jsonMode {
		return errors.New("session list accepts only options; select one output mode")
	}
	list := func() ([]mcpListedSession, error) {
		query, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return listMCPSessions(query, *endpoint)
	}
	c := standaloneMatrix(input, out, *plain || *jsonMode)
	for {
		rows, err := list()
		if err != nil {
			return err
		}
		if *jsonMode {
			return json.NewEncoder(out).Encode(struct {
				Sessions []mcpListedSession `json:"sessions"`
			}{rows})
		}
		p := sessionListPage(*endpoint, rows)
		refresh, err := c.interact(ctx, p, func(cmd interactive.Selection) (bool, error) {
			if cmd.Key == "xa" {
				return true, releaseListedSessions(ctx, c, *endpoint, rows, true, list)
			}
			for _, row := range rows {
				if row.Generation == "" || row.Generation != cmd.ID {
					continue
				}
				switch cmd.Key {
				case "i":
					return false, c.details(row)
				case "x":
					return true, releaseListedSessions(ctx, c, *endpoint, []mcpListedSession{row}, false, list)
				case "":
					path, err := config.DefaultPath()
					if err != nil {
						return false, err
					}
					d, err := config.ReadDefaults(path)
					if err != nil {
						return false, err
					}
					view := flag.NewFlagSet("view", flag.ContinueOnError)
					prefs := defineTerminalFlags(view)
					display, err := prefs.display(view, d.Terminal, new(true))
					if err != nil {
						return false, err
					}
					factory := func(ctx context.Context, endpoint, ref string) (attachSession, error) {
						return attachReviewedTarget(ctx, endpoint, "session_id", ref, &row)
					}
					return true, runAttachedSession(ctx, *endpoint, row.Reference, display, input, out, factory, nil, nil)
				}
			}
			return false, errSessionListChanged
		})
		if err != nil || !refresh {
			return err
		}
	}
}

func releaseListedSessions(ctx context.Context, c matrixConsole, endpoint string, expected []mcpListedSession, all bool, list func() ([]mcpListedSession, error)) error {
	if len(expected) == 0 {
		return errors.New("no displayed Sessions to release")
	}
	target := expected[0].Reference
	if all {
		target = ""
	}
	verify := func(preview guiapi.ReleasePreview) error {
		if len(preview.Targets) != len(expected) {
			return errSessionListChanged
		}
		live, err := list()
		if err != nil {
			return err
		}
		members := make(map[string]mcpListedSession, len(expected))
		for _, row := range expected {
			members[row.Reference] = row
		}
		seen := make(map[string]bool, len(preview.Targets))
		for _, row := range preview.Targets {
			if seen[row.Reference] {
				return errSessionListChanged
			}
			seen[row.Reference] = true
			if members[row.Reference].ID != row.ID {
				return errSessionListChanged
			}
		}
		for _, row := range live {
			want, ok := members[row.Reference]
			if ok && want.Generation != "" && row.Generation == want.Generation && row.ID == want.ID && row.State == "open" {
				delete(members, row.Reference)
			}
		}
		if len(members) != 0 {
			return errSessionListChanged
		}
		return nil
	}
	if c.confirm == nil {
		return errors.New("release requires interactive confirmation")
	}
	return releaseConnections(ctx, endpoint, target, all, c.out, verify, c.confirm)
}
