package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func runChannel(ctx context.Context, args []string, output io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(output, `Usage: channelterm channel <action>
  create NAME serial PORT
  create NAME ssh USER@HOST [PORT]
  list
  info NAME
  rename CHANNEL_ID NEW_NAME
  remove CHANNEL_ID
  show-to CHANNEL_ID AGENT_ID
  hide-from CHANNEL_ID AGENT_ID

Manage the saved catalog of the local Host account. Create, list and info return JSON.
Use the ID returned by create for changes. Removing a definition leaves live Sessions alone.`)
		return err
	}
	catalog, err := config.DefaultChannelCatalog()
	if err != nil {
		return err
	}
	switch args[0] {
	case "list", "info":
		if (args[0] == "list" && len(args) != 1) || (args[0] == "info" && len(args) != 2) {
			break
		}
		channels, err := catalog.List()
		if err != nil {
			return err
		}
		if args[0] == "list" {
			return json.NewEncoder(output).Encode(channels)
		}
		for _, c := range channels {
			if c.Name == args[1] {
				return json.NewEncoder(output).Encode(c)
			}
		}
		return errors.New("Channel nickname not found")
	case "create":
		if len(args) != 4 && len(args) != 5 {
			break
		}
		var port int
		if len(args) == 5 {
			if args[2] != "ssh" {
				break
			}
			port, err = strconv.Atoi(args[4])
			if err != nil || port < 1 || port > 65535 {
				return errors.New("SSH port must be from 1 to 65535")
			}
		}
		resource, err := catalog.Create(ctx, args[1], args[2], args[3], port)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(resource)
	case "rename":
		if len(args) == 3 {
			return catalog.Rename(ctx, args[1], args[2])
		}
	case "remove":
		if len(args) == 2 {
			return catalog.Remove(ctx, args[1])
		}
	case "show-to", "hide-from":
		if len(args) != 3 {
			break
		}
		visible := args[0] == "show-to"
		store, err := config.DefaultClientStore()
		if err != nil {
			return err
		}
		return catalog.SetVisibility(ctx, store, args[1], args[2], visible)
	}
	return errors.New("invalid channel arguments; see channel --help")
}
