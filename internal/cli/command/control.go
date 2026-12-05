package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// runControl looks up a captured generation without attaching to, resolving,
// or taking control of the current occupant of the original Session ID.
func runControl(ctx context.Context, args []string, output io.Writer) error {
	const usage = "Usage: channelterm control result [--endpoint MCP_URL] SESSION_ID CONTROL_GENERATION [OPERATION_ID]\nPrint the retained takeover and cleanup receipt as JSON. Supply the original identifiers from the takeover. An idle generation can have an empty operation ID."
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(output, usage)
		return err
	}
	if args[0] != "result" {
		return errors.New(usage)
	}
	flags := flag.NewFlagSet("control result", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.Usage = func() { fmt.Fprintln(output, usage) }
	endpoint := flags.String("endpoint", "", "executing Host MCP URL")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() < 2 || flags.NArg() > 3 || flags.Arg(0) == "" || flags.Arg(1) == "" {
		return errors.New(usage)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client, err := connectOperatorMCP(ctx, *endpoint)
	if err != nil {
		return err
	}
	defer client.Close()
	q := map[string]any{"action": "result", "session_id": flags.Arg(0), "version": flags.Arg(1), "operation_id": flags.Arg(2)}
	var reply struct {
		Result app.ControlResult `json:"result"`
	}
	if err := client.controlCall(ctx, q, &reply); err != nil {
		return err
	}
	r := reply.Result
	if r.SessionID != flags.Arg(0) || r.Version != flags.Arg(1) || r.OperationID != flags.Arg(2) || r.Status == "" || r.Recovery == "" {
		return errors.New("Host returned an invalid control result")
	}
	return json.NewEncoder(output).Encode(r)
}

// connectOperatorMCP keeps explicit targets separate from the default local
// credential and selects the Host's authenticated human operator audience.
func connectOperatorMCP(ctx context.Context, endpoint string) (*instanceMCPClient, error) {
	_, token, err := hostManagementTarget(ctx, endpoint, "")
	if err != nil {
		return nil, err
	}
	if !config.IsManagementToken(token) {
		return nil, errors.New("this command requires the executing Host's operator credential")
	}
	address := endpoint
	if address == "" {
		address = defaultMCPEndpoint
	}
	client, _, err := connectMCPClient(context.WithValue(ctx, localHTTPTokenKey{}, token), address)
	return client, err
}
