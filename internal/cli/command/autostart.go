package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	selfinstall "github.com/akira-init1/ChannelTerm/internal/install"
)

func runAutostart(ctx context.Context, args []string, out io.Writer) error {
	const usage = "Usage: channelterm mcp autostart enable|disable|status [--boot] [--json]"
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "--help", "-h":
		fmt.Fprintln(out, usage)
		return nil
	case "run":
		if len(args) != 1 {
			return errors.New(usage)
		}
		return serveMCPCommand(ctx, []string{"--transport", "http"}, nil, out, "autostart")
	case "enable", "disable", "status":
	default:
		return errors.New(usage)
	}
	flags := flag.NewFlagSet("autostart", flag.ContinueOnError)
	flags.SetOutput(out)
	boot := flags.Bool("boot", false, "manage unattended startup instead of login startup")
	asJSON := flags.Bool("json", false, "print the registration state as JSON")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New(usage)
	}
	manager, err := selfinstall.NewDefault(selfinstall.BuildInfo{})
	if err != nil {
		return err
	}
	enabled, err := manager.Autostart(ctx, args[0], *boot)
	if err != nil {
		return err
	}
	mode := "login"
	if *boot {
		mode = "boot"
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(map[string]any{"mode": mode, "enabled": enabled})
	}
	_, err = fmt.Fprintf(out, "Host autostart (%s) enabled: %t\n", mode, enabled)
	return err
}
