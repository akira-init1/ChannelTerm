package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"golang.org/x/term"
)

// runAgentList keeps the public identity JSON envelope and adds the saved
// device grant to each row. Older Hosts can still supply the identity metadata.
func runAgentList(ctx context.Context, endpoint string, output io.Writer) error {
	permissions, err := listAgentPermissions(ctx, endpoint)
	encoder := json.NewEncoder(output)
	if errors.Is(err, agentManagementHTTPError(http.StatusBadRequest)) {
		result, err := manageAgent(ctx, endpoint, app.AgentRequest{Action: "list"})
		if err != nil {
			return err
		}
		return encoder.Encode(result)
	}
	if err != nil {
		return err
	}
	return encoder.Encode(struct {
		Agents []config.AgentPermission `json:"agents,omitempty"`
	}{Agents: permissions})
}

// listAgentPermissions reads the same authenticated snapshot used by the GUI.
func listAgentPermissions(ctx context.Context, endpoint string) ([]config.AgentPermission, error) {
	result, err := manageAgent(ctx, endpoint, app.AgentRequest{Action: "list_permissions"})
	if err != nil {
		return nil, err
	}
	if result.Permissions == nil {
		return nil, errors.New("Host did not return an Agent permission list")
	}
	permissions := *result.Permissions
	seen := make(map[string]bool, len(permissions))
	for _, row := range permissions {
		if err := row.AgentIdentity.Validate(); err != nil {
			return nil, err
		}
		if seen[row.ID] {
			return nil, errors.New("Host returned a duplicate Agent ID")
		}
		seen[row.ID] = true
	}
	return permissions, nil
}

// runAgentAccess resolves a public selector to one stable ID before applying
// a Host-wide grant through the existing Agent administration path.
func runAgentAccess(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet("agent access", flag.ContinueOnError)
	flags.SetOutput(output)
	endpoint := flags.String("endpoint", "", "target Host MCP URL (HTTPS or loopback HTTP)")
	write := flags.Bool("write", false, "allow device operations across the target Host")
	readOnly := flags.Bool("read-only", false, "allow reads and reject new device operations")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm agent access [--endpoint MCP_URL] [AGENT_NAME_OR_ID (--write | --read-only)]")
		fmt.Fprintln(output, "With no Agent argument, use Up/Down and Enter to select an Agent and review the change.")
		fmt.Fprintln(output, "For scripts, specify a full ID or unique exact display name and one access flag.")
		fmt.Fprintln(output, "An explicit endpoint requires the target Host's management credential in CHANNELTERM_HTTP_AUTH_TOKEN.")
		flags.PrintDefaults()
	}
	ordered, err := interspersedFlagArgs(flags, args)
	if err != nil {
		return err
	}
	if err := flags.Parse(ordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	interactive := flags.NArg() == 0 && !flagWasProvided(flags, "write") && !flagWasProvided(flags, "read-only")
	if !interactive && (flags.NArg() != 1 || flags.Arg(0) == "" || *write == *readOnly ||
		(flagWasProvided(flags, "write") && flagWasProvided(flags, "read-only"))) {
		return errors.New("specify an Agent name or full ID and exactly one of --write or --read-only; see agent access --help")
	}
	console, _ := input.(*os.File)
	if interactive && (console == nil || !term.IsTerminal(int(console.Fd()))) {
		return errors.New("interactive Agent access requires a terminal; use channelterm agent access AGENT_NAME_OR_ID --write or --read-only")
	}
	permissions, err := listAgentPermissions(ctx, *endpoint)
	if errors.Is(err, agentManagementHTTPError(http.StatusBadRequest)) {
		return errors.New("Host did not accept Agent permission listing; check the target Host version and use agent access --help")
	}
	if err != nil {
		return err
	}
	host := "the local Host account"
	if *endpoint != "" {
		host = fmt.Sprintf("Host at %q", *endpoint)
	}
	var selected config.AgentPermission
	allowWrite := *write
	if interactive {
		if len(permissions) == 0 {
			_, err := fmt.Fprintf(output, "No Agent identities registered on %s.\n", host)
			return err
		}
		selected, allowWrite, err = promptAgentAccess(ctx, console, output, host, permissions)
		if err != nil {
			return err
		}
		if selected.ID == "" {
			_, err := fmt.Fprintln(output, "Cancelled.")
			return err
		}
	} else {
		selected, err = matchAgentPermission(permissions, flags.Arg(0))
		if err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	action := "revoke_write"
	if allowWrite {
		action = "grant_write"
	}
	if _, err := manageAgent(ctx, *endpoint, app.AgentRequest{Action: action, ID: selected.ID}); err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "Saved device access for %q (%s) on %s: %s.\n", selected.Name, selected.ID, host, deviceAccessLabel(allowWrite))
	return err
}

// matchAgentPermission gives full IDs precedence. A name must match exactly
// one identity, even if one of the matching credentials is revoked.
func matchAgentPermission(permissions []config.AgentPermission, selector string) (config.AgentPermission, error) {
	var match config.AgentPermission
	matches := 0
	for _, permission := range permissions {
		if permission.ID == selector {
			return permission, nil
		}
		if permission.Name == selector {
			match = permission
			matches++
		}
	}
	switch matches {
	case 0:
		return config.AgentPermission{}, fmt.Errorf("no Agent with full ID or exact display name %q on the target Host; use agent access to select one", selector)
	case 1:
		return match, nil
	default:
		return config.AgentPermission{}, fmt.Errorf("multiple Agents are named %q; use agent access to choose one or specify its full ID", selector)
	}
}

func deviceAccessLabel(write bool) string {
	if write {
		return "device operations allowed"
	}
	return "read-only"
}

// promptAgentAccess collects an explicit confirmation after reviewing the
// selected identity, current credential status, and target Host's grant.
// A zero identity indicates the operator declined or quit without a change.
func promptAgentAccess(ctx context.Context, console *os.File, output io.Writer, host string, permissions []config.AgentPermission) (config.AgentPermission, bool, error) {
	if _, err := fmt.Fprintf(output, "Agent identities on %s (Up/Down, Enter to select, q to cancel)\n", host); err != nil {
		return config.AgentPermission{}, false, err
	}
	rows := make([]string, len(permissions))
	for i, row := range permissions {
		rows[i] = fmt.Sprintf("%q (%s, %s) | Device access: %s | Credential: %s", row.Name, row.Type, row.ID, deviceAccessLabel(row.WriteAllowed), row.Status)
		if _, err := fmt.Fprintf(output, "  %d. %s\n", i+1, rows[i]); err != nil {
			return config.AgentPermission{}, false, err
		}
	}
	index, err := terminalinput.ReadSelection(ctx, console, len(rows), func(index int) error {
		_, err := fmt.Fprintf(output, "> %d. %s\r\n", index+1, rows[index])
		return err
	})
	if err != nil || index < 0 {
		return config.AgentPermission{}, false, err
	}
	selected := permissions[index]
	if _, err := fmt.Fprintln(output, "Choose device access (Up/Down, Enter to select, q to cancel)\n  1. Read-only\n  2. Device operations allowed"); err != nil {
		return config.AgentPermission{}, false, err
	}
	choice, err := terminalinput.ReadSelection(ctx, console, 2, func(index int) error {
		_, err := fmt.Fprintf(output, "> %d. %s\r\n", index+1, deviceAccessLabel(index == 1))
		return err
	})
	if err != nil || choice < 0 {
		return config.AgentPermission{}, false, err
	}
	allowWrite := choice == 1
	if _, err := fmt.Fprintf(output, "Agent: %s\nTarget: %s\nDevice access: %s -> %s\n", rows[index], host, deviceAccessLabel(selected.WriteAllowed), deviceAccessLabel(allowWrite)); err != nil {
		return config.AgentPermission{}, false, err
	}
	scope := "Keep reads and deny new device operations across this Host. Previously accepted work can continue."
	if allowWrite {
		scope = "Allow device operations across this Host, including writes and connection operations. Session control and lease requirements still apply."
	}
	if _, err := fmt.Fprintln(output, scope); err != nil {
		return config.AgentPermission{}, false, err
	}
	answer, err := terminalinput.ReadLine(ctx, console, output, "Type yes to apply [no]: ", false)
	if err != nil || !strings.EqualFold(strings.TrimSpace(string(answer)), "yes") {
		return config.AgentPermission{}, false, err
	}
	return selected, allowWrite, nil
}
