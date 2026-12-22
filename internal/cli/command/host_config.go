package command

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func hostSettings() (config.Host, error) {
	path, err := config.DefaultPath()
	if err != nil {
		return config.Host{}, err
	}
	file, err := config.Load(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return config.Host{}, err
	}
	h := file.Host
	if h.Listen == "" {
		h.Listen = defaultMCPListen
	}
	if h.Path == "" {
		h.Path = defaultMCPPath
	}
	if h.Path == sshControlPath {
		return config.Host{}, errors.New("host.path conflicts with local control")
	}
	return h, nil
}

// Do not silently direct commands to another Host after a configuration error.
// An explicit --endpoint remains usable for recovery.
func configuredHostEndpoint() string {
	h, err := hostSettings()
	if err != nil {
		return ""
	}
	return httpEndpoint(h.Listen, h.Path)
}

func runHostConfig(args []string, out io.Writer) error {
	usage := "Usage: channelterm mcp config show [--json] | set idle-timeout|agent-idle-timeout|keep-detached|listen|path VALUE"
	if len(args) == 1 && args[0] == "--help" {
		fmt.Fprintln(out, usage)
		return nil
	}
	if len(args) == 3 && args[0] == "set" {
		path, err := config.DefaultPath()
		if err != nil {
			return err
		}
		if args[1] == "path" && args[2] == sshControlPath {
			return errors.New("reserved Host path")
		}
		if err := config.StoreHostSetting(path, strings.ReplaceAll(args[1], "-", "_"), args[2]); err != nil {
			return err
		}
		fmt.Fprintln(out, "Saved. Existing Hosts and client registrations are unchanged.")
		return nil
	}
	if len(args) == 0 || args[0] != "show" || len(args) > 2 || len(args) == 2 && args[1] != "--json" {
		return errors.New(usage)
	}
	h, err := hostSettings()
	if err != nil {
		return err
	}
	if len(args) == 2 {
		return json.NewEncoder(out).Encode(map[string]any{"listen": h.Listen, "path": h.Path, "idle_timeout": h.IdleSeconds(), "agent_idle_timeout": h.AgentIdleSeconds(), "keep_detached": h.KeepDetached})
	}
	_, err = fmt.Fprintf(out, "[host]\nlisten = %q\npath = %q\nidle_timeout = %d\nagent_idle_timeout = %d\nkeep_detached = %t\n", h.Listen, h.Path, h.IdleSeconds(), h.AgentIdleSeconds(), h.KeepDetached)
	return err
}
