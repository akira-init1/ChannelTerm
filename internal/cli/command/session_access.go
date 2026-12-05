package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func runSessionAccess(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("agent session-access", flag.ContinueOnError)
	flags.SetOutput(out)
	endpoint := flags.String("endpoint", "", "executing Host MCP URL")
	flags.Usage = func() {
		fmt.Fprintln(out, "Usage: channelterm agent session-access [--endpoint MCP_URL] read|write|exec|uboot|rsp grant|revoke SESSION_ID REGISTRATION_GENERATION AGENT_ID [GRANT_REFERENCE]")
		fmt.Fprintln(out, "Verify the temporary Session with list --json. For grant, supply the current clients grant-ref value. Binding or closing the Session ends temporary access.")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	args = flags.Args()
	if len(args) < 5 || !config.ValidTerminalOperation(args[0]) || !(args[1] == "grant" && len(args) == 6 || args[1] == "revoke" && len(args) == 5) {
		return errors.New("invalid arguments; see agent session-access --help")
	}
	q := guiapi.SessionAccessRequest{Operation: args[0], Action: args[1], SessionID: args[2], Generation: args[3], ClientID: args[4]}
	if q.Action == "grant" {
		q.Issuance = args[5]
	}
	status, err := postChannelManagement(ctx, *endpoint, guiapi.SessionAccessPath, q)
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return fmt.Errorf("temporary Session %s permission: HTTP %d; verify the management credential, unbound registration and credential reference", q.Operation, status)
	}
	_, err = fmt.Fprintf(out, "Executing Host applied the temporary Session %s permission.\n", q.Operation)
	return err
}
