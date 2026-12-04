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

func runAgentInstances(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet("agent instances", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm agent instances [--agent ID] [--endpoint MCP_URL]\nList public Host presence records as JSON. Display labels and instance IDs alone cannot prove the origin of a later request or approve collaboration.")
	}
	endpoint := flags.String("endpoint", "", "executing Host MCP URL")
	agent := flags.String("agent", "", "registered Agent ID")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *agent != "" && !config.ValidClientID(*agent) {
		return errors.New("expected an optional registered Agent ID; see agent instances --help")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client, err := connectOperatorMCP(ctx, *endpoint)
	if err != nil {
		return err
	}
	defer client.Close()
	var reply struct {
		Instances []app.ClientInstance `json:"instances"`
	}
	if err := callMCPTool(ctx, client.ClientSession, "client_instance", map[string]any{"action": "list"}, &reply); err != nil {
		return err
	}
	if reply.Instances == nil {
		return errors.New("invalid Host instance inventory")
	}
	visible := reply.Instances[:0]
	for _, instance := range reply.Instances {
		if instance.Client.Kind == "agent" && (*agent == "" || *agent == instance.Client.ID) {
			visible = append(visible, instance)
		}
	}
	return json.NewEncoder(output).Encode(visible)
}
