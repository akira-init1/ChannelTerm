package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"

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

func sessionListPage(rows []mcpListedSession) interactive.Page {
	p := interactive.Page{Title: "Sessions", Scope: "Host: Online", Prompt: "ChannelTerm:session> ", RowDefault: "attach",
		EmptyMessage: "No active Sessions. Start a shared Serial or SSH connection, then refresh.",
		Fields:       []interactive.Field{{Label: "Label"}, {Label: "Endpoint"}, {Label: "Session"}, {Label: "State"}},
		RowActions:   []interactive.Field{{Key: "i", Label: "Details", Kind: interactive.ActionField}, {Key: "x", Label: "Release", Sensitive: true, Kind: interactive.ActionField}},
		Actions:      matrixNavigation()}
	if len(rows) > 0 {
		p.Actions = append([]interactive.Field{{Key: "xa", Label: "Release all", Sensitive: true, Kind: interactive.ActionField}}, p.Actions...)
	}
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
	c := standaloneMatrix(input, out, *plain || *jsonMode)
	if *jsonMode {
		query, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		rows, err := listMCPSessions(query, *endpoint)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(struct {
			Sessions []mcpListedSession `json:"sessions"`
		}{rows})
	}
	return showSessionList(ctx, c, input, *endpoint)
}

// querySessionSnapshot bounds a human refresh, including HTTP response reads.
// The SDK may report cancellation when the enclosing query deadline expires.
func querySessionSnapshot(ctx context.Context, endpoint string, read func(context.Context, string) ([]mcpListedSession, error)) ([]mcpListedSession, error) {
	query, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rows, err := read(query, endpoint)
	if err != nil && query.Err() != nil {
		return nil, query.Err()
	}
	return rows, err
}

func hostQueryState(err error) string {
	var networkError net.Error
	var responseFailure inventoryResponseFailure
	errors.As(err, &responseFailure)
	switch {
	case hostListenerRefused(err):
		return "Offline"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkError) && networkError.Timeout():
		return "Request timed out"

	case responseFailure.status == http.StatusUnauthorized:
		return "Authentication failed"
	case responseFailure.status == http.StatusForbidden:
		return "Access denied"
	case errors.As(err, &networkError):
		return "Unreachable"
	case responseFailure.error != nil:
		return "Protocol error"
	default:
		return "Query error"
	}
}

func showHostQueryDetails(c matrixConsole, endpoint, state string, err error) error {
	detail := listMCPStatus{Endpoint: endpoint, State: state}
	if err != nil {
		detail.Detail = err.Error()
	}
	return c.details(detail)
}

func showSessionList(ctx context.Context, c matrixConsole, input io.Reader, endpoint string) error {
	list := func() ([]mcpListedSession, error) {
		return querySessionSnapshot(ctx, endpoint, listMCPSessions)
	}
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		rows, queryErr := list()
		p := sessionListPage(rows)
		if queryErr != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			if c.reload != nil && c.reload.page != nil {
				return false, queryErr
			}
			state := hostQueryState(queryErr)
			p.Scope = "Host: " + state
			p.EmptyMessage = "Unable to query active sessions."
			if state == "Offline" {
				if endpoint == defaultMCPEndpoint {
					p.EmptyMessage += "\n\nStart a connection or run:\n  cterm mcp --transport http"
				} else {
					p.EmptyMessage += "\n\nCheck the selected Host endpoint and start its listener."
				}
			} else {
				p.EmptyMessage += " Inspect Host details for the diagnostic."
			}
			if c.prompt == nil {
				if state == "Offline" {
					return false, fmt.Errorf("%s. %s", p.Scope, p.EmptyMessage)
				}
				return false, fmt.Errorf("%s: %w", p.Scope, queryErr)
			}
		}
		p.Scope = inventoryScope(p.Scope, endpoint)
		p.Actions = append(p.Actions, interactive.Field{Key: "i", Label: "Host details", Kind: interactive.ActionField})
		refresh, err := c.interact(ctx, p, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
			if cmd.Key == "i" && cmd.ID == "" {
				return false, showHostQueryDetails(c, endpoint, p.Scope, queryErr)
			}
			if cmd.Key == "xa" {
				return true, releaseListedSessions(ctx, c, endpoint, rows, true, list)
			}
			for _, row := range rows {
				if row.Generation == "" || row.Generation != cmd.ID {
					continue
				}
				switch cmd.Key {
				case "i":
					return false, c.details(row)
				case "x":
					return true, releaseListedSessions(ctx, c, endpoint, []mcpListedSession{row}, false, list)
				case "":
					path, err := config.DefaultPath()
					if err != nil {
						return false, err
					}
					d, err := config.ReadDefaults(path)
					if err != nil {
						return false, err
					}
					return true, openReviewedSession(ctx, input, c.terminalOutput(), path, endpoint, d, row)
				}
			}
			return false, errSessionListChanged
		})
		return refresh, err
	})
}

func releaseListedSessions(ctx context.Context, c matrixConsole, endpoint string, expected []mcpListedSession, all bool, list func() ([]mcpListedSession, error)) error {
	if len(expected) == 0 {
		return errors.New("no displayed Sessions to release")
	}
	target := expected[0].Reference
	if all {
		target = ""
	}
	var reviewed guiapi.ReleasePreview
	verify := func(preview guiapi.ReleasePreview) error {
		if len(preview.Targets) != len(expected) {
			return errSessionListChanged
		}
		live, err := list()
		if err != nil {
			return err
		}
		if all && len(live) != len(expected) {
			return errSessionListChanged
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
		reviewed = preview
		return nil
	}
	if c.confirm == nil && c.freshLine == nil {
		return errors.New("release requires interactive confirmation")
	}
	confirm := func(ctx context.Context, question string) (bool, error) {
		ids := map[string]bool{}
		for _, row := range expected {
			ids[row.Generation] = true
		}
		var body strings.Builder
		fmt.Fprintf(&body, "Release %d Session(s):", len(reviewed.Targets))
		for _, r := range reviewed.Targets {
			fmt.Fprintf(&body, "\n  %q  %q  %q  %q  %q", r.Reference, r.Endpoint, r.Transport, r.Reason, r.ID)
		}
		return c.confirmTargets(ctx, ids, body.String(), question)
	}
	return releaseConnections(ctx, endpoint, target, all, c.out, verify, confirm)
}

func inventoryScope(state, endpoint string) string {
	if endpoint != "" && endpoint != defaultMCPEndpoint {
		return state + " (" + hostAuthority(endpoint) + ")"
	}
	if state == "Host: Online" {
		return state + " (Local Host)"
	}
	return state
}
