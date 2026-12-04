package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func runValve(ctx context.Context, args []string, output io.Writer) error {
	const usage = "Usage: channelterm valve status|open|close [--endpoint MCP_URL]\nManage the current Host's Master Valve. The Host starts closed. Opening permits new, independently authorized calls. Closing fences AI device access. JSON reports admission, not completion of remote cleanup."
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(output, usage)
		return err
	}
	action := args[0]
	if action != "status" && action != "open" && action != "close" {
		return errors.New("expected valve status, open or close")
	}
	flags := flag.NewFlagSet("valve "+action, flag.ContinueOnError)
	flags.SetOutput(output)
	endpoint := flags.String("endpoint", "", "executing Host MCP URL")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected valve arguments")
	}
	response, err := channelManagementRequest(ctx, *endpoint, guiapi.ValvePath, map[string]string{"action": action})
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("valve request rejected (HTTP %d); verify the Host and operator credential", response.StatusCode)
	}
	var status struct {
		Scope string `json:"scope"`
		Open  *bool  `json:"open"`
	}
	d := json.NewDecoder(io.LimitReader(response.Body, 4096))
	if d.Decode(&status) != nil || d.Decode(new(any)) != io.EOF || status.Scope != "host" || status.Open == nil || action == "open" && !*status.Open || action == "close" && *status.Open {
		return errors.New("invalid Master Valve receipt")
	}
	return json.NewEncoder(output).Encode(status)
}
