package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func runValve(ctx context.Context, args []string, output io.Writer) error {
	const usage = "Usage: channelterm valve status|open|close [--channel CHANNEL_ID] [--endpoint MCP_URL]\nManage the selected Host's Master Valve or one saved Channel by immutable ID. This Host preserves explicit Channel closures across restarts. The Master Valve starts closed. JSON reports local admission; inspect original operations for cleanup."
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
	request := map[string]string{"action": action}
	flags.Func("channel", "immutable saved Channel ID", func(id string) error {
		if !config.ValidChannelID(id) || request["channel_id"] != "" {
			return errors.New("expected one immutable saved Channel ID")
		}
		request["channel_id"] = id
		request["action"] = "channel_" + action
		return nil
	})
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected valve arguments")
	}
	status, err := requestValve(ctx, *endpoint, action, request["channel_id"])
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(status)
}

type valveState struct {
	Scope      string `json:"scope"`
	Open       *bool  `json:"open"`
	ChannelID  string `json:"channel_id,omitempty"`
	MasterOpen *bool  `json:"master_open,omitempty"`
	ManualOnly *bool  `json:"endpoint_manual_only,omitempty"`
}

func requestValve(ctx context.Context, endpoint, action, channelID string) (status valveState, err error) {
	request := map[string]string{"action": action}
	if channelID != "" {
		request["action"] = "channel_" + action
		request["channel_id"] = channelID
	}
	response, err := channelManagementRequest(ctx, endpoint, guiapi.ValvePath, request)
	if err != nil {
		return status, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusInternalServerError && request["channel_id"] != "" {
		return status, errors.New("Channel Valve persistence unconfirmed; inspect this Host and retry before relying on restart behavior")
	}
	if response.StatusCode != http.StatusOK {
		return status, fmt.Errorf("valve request rejected (HTTP %d); verify the Host, operator credential and any saved Channel ID", response.StatusCode)
	}

	d := json.NewDecoder(io.LimitReader(response.Body, 4096))
	if d.Decode(&status) != nil || d.Decode(new(any)) != io.EOF || status.Open == nil {
		return status, errors.New("invalid valve receipt")
	}
	if id := request["channel_id"]; id != "" {
		if status.Scope != "channel" || status.ChannelID != id || status.MasterOpen == nil || status.ManualOnly == nil {
			return status, errors.New("invalid Channel Valve receipt")
		}
	} else {
		if status.Scope != "host" || status.ChannelID != "" || status.MasterOpen != nil || status.ManualOnly != nil {
			return status, errors.New("invalid Host scope in Master Valve receipt")
		}
	}
	if action == "open" && !*status.Open || action == "close" && *status.Open {
		return status, errors.New("unexpected valve state")
	}
	return status, nil
}
