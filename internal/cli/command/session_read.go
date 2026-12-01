package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func runSessionRead(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("agent session-read", flag.ContinueOnError)
	flags.SetOutput(out)
	endpoint := flags.String("endpoint", "", "executing Host MCP URL")
	flags.Usage = func() {
		fmt.Fprintln(out, "Usage: channelterm agent session-read [--endpoint MCP_URL] grant|revoke SESSION_ID REGISTRATION_GENERATION AGENT_ID [GRANT_REFERENCE]")
		fmt.Fprintln(out, "Verify the temporary Session with list --json. For grant, supply the current clients grant-ref value. Binding or closing the Session ends temporary access.")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	args = flags.Args()
	if len(args) < 4 || !(args[0] == "grant" && len(args) == 5 || args[0] == "revoke" && len(args) == 4) {
		return errors.New("invalid arguments; see agent session-read --help")
	}
	q := guiapi.SessionReadRequest{Action: args[0], SessionID: args[1], Generation: args[2], ClientID: args[3]}
	if q.Action == "grant" {
		q.Issuance = args[4]
	}
	status, err := postChannelManagement(ctx, *endpoint, guiapi.SessionReadPath, q)
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return fmt.Errorf("temporary Session read permission: HTTP %d; verify the management credential, unbound registration and credential reference", status)
	}
	_, err = fmt.Fprintln(out, "Executing Host applied the temporary Session read permission.")
	return err
}
