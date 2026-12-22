package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"
)

type hostReport struct {
	Endpoint string            `json:"endpoint"`
	PID      int               `json:"pid"`
	Instance string            `json:"instance"`
	Runtime  *hostRuntimeInfo  `json:"runtime"`
	Sessions []reportedSession `json:"sessions"`
}
type reportedSession struct {
	ID        string `json:"session_id"`
	Reference string `json:"session_ref"`
	Transport string `json:"transport"`
	Endpoint  string `json:"endpoint"`
	Label     string `json:"label"`
}

func printHostReports(out io.Writer, views []hostView, asJSON bool) error {
	reports := make([]hostReport, 0, len(views))
	for _, v := range views {
		r := hostReport{Endpoint: v.Record.endpoint(), PID: v.Record.PID, Instance: v.Record.Instance, Runtime: v.Runtime, Sessions: []reportedSession{}}
		for _, s := range v.Sessions {
			m := s.Metadata
			r.Sessions = append(r.Sessions, reportedSession{ID: s.ID, Reference: m.Reference, Transport: m.Transport, Endpoint: m.Endpoint, Label: m.Label})
		}
		reports = append(reports, r)
		if asJSON {
			continue
		}
		fmt.Fprintf(out, "Running  %s  PID %d  Sessions %d\n", v.Record.endpoint(), v.Record.PID, len(v.Sessions))
		info := r.Runtime
		if info != nil {
			terminals, kept := 0, 0
			for _, row := range info.Usage {
				terminals += row.Terminals
				if row.Kept {
					kept++
				}
			}
			idle := "Disabled (" + info.Source + ")"
			if info.Source == "cli" || info.Source == "agent" {
				switch {
				case info.Reason == "disabled" || (info.IdleTimeout == 0 && info.Usage == nil):
					idle = "Disabled (legacy Host)"
				case info.Remaining != nil && info.AgentIdleTimeout > 0:
					idle = fmt.Sprintf("Countdown %ds", *info.Remaining)
				case info.Remaining != nil && info.IdleTimeout > 0:
					idle = fmt.Sprintf("Countdown %ds / %ds", *info.Remaining, info.IdleTimeout)
				case info.IdleTimeout == 0:
					idle = "Immediate when idle"
				default:
					idle = "Paused"
				}
				if info.Reason != "" && info.Reason != "disabled" && info.Remaining == nil {
					idle += " (" + info.Reason + ")"
				}
			}
			fmt.Fprintf(out, "  Started by %s  Uptime %ds\n", info.Source, info.Uptime)
			if info.Usage != nil {
				fmt.Fprintf(out, "  Terminals %d  Active calls %d  Kept %d  Keep detached %s\n", terminals, info.ActiveCalls, kept, onOff(info.KeepDetached))
			}
			if info.AgentIdleTimeout > 0 {
				fmt.Fprintf(out, "  Agent idle timeout %ds  After last terminal %ds\n  Auto exit %s\n", info.AgentIdleTimeout, info.IdleTimeout, idle)
			} else {
				fmt.Fprintf(out, "  Idle timeout %ds  Auto exit %s\n", info.IdleTimeout, idle)
			}
		} else {
			fmt.Fprintln(out, "  Runtime details unavailable on this Host")
		}
		for _, s := range v.Sessions {
			detail := ""
			if info != nil {
				if row, ok := info.Usage[s.ID]; ok {
					detail = "  " + row.summary()
				}
			}
			fmt.Fprintln(out, "  "+s.description()+detail)
		}
	}
	if asJSON {
		return json.NewEncoder(out).Encode(reports)
	}
	if len(views) == 0 {
		fmt.Fprintln(out, "No local managed Hosts running.")
	}
	return nil
}

func runHostCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	action := args[0]
	switch action {
	case "config":
		return runHostConfig(args[1:], out)
	case "autostart":
		return runAutostart(ctx, args[1:], out)
	}
	fs := flag.NewFlagSet("mcp "+action, flag.ContinueOnError)
	fs.SetOutput(out)
	endpoint := new(string)
	if action != "list" {
		endpoint = hostEndpointFlag(fs, "local Host")
	}
	var asJSON, watch bool
	if action == "status" {
		fs.BoolVar(&watch, "watch", false, "refresh in the current terminal once per second")
	}
	switch action {
	case "status", "list", "doctor":
		fs.BoolVar(&asJSON, "json", false, "print verified Hosts as a JSON array")
	case "start", "stop", "restart":
	default:
		return fmt.Errorf("unknown mcp command %q; see mcp --help", action)
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if action == "list" {
		views, err := discoverHosts(ctx)
		if err != nil {
			return fmt.Errorf("Host discovery incomplete: %w", err)
		}
		return printHostReports(out, views, asJSON)
	}
	if *endpoint == "" {
		if _, err := hostSettings(); err != nil {
			return err
		}
	}
	u, err := localSSHHostEndpoint(*endpoint)
	if err != nil {
		return errors.New("management requires a local loopback HTTP endpoint with port and path")
	}
	if watch {
		if asJSON {
			return errors.New("--watch cannot be combined with --json")
		}
		return watchHost(ctx, *endpoint, out)
	}
	if action == "stop" {
		return manageLocalHost(ctx, "", *endpoint, flagWasProvided(fs, "endpoint"), in, out)
	}
	if action == "restart" {
		if err := stopEmptyHost(ctx, *endpoint); err != nil {
			return err
		}
	}
	if action == "start" || action == "restart" {
		if err := startLocalHost(ctx, *endpoint, "manual"); err != nil {
			return err
		}
	}
	view, err := inspectHost(ctx, *endpoint)
	if err != nil {
		if hostConnectionRefused(err) {
			return fmt.Errorf("no Host listening at %s; run channelterm mcp start --endpoint %s", *endpoint, endpointArgument(*endpoint))
		}
		return fmt.Errorf("cannot verify %s; check the port owner, MCP path and local credentials: %w", u.Host, err)
	}
	if action == "doctor" {
		check, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		client, _, err := connectMCPClient(check, *endpoint)
		if err != nil {
			return err
		}
		defer client.Close()
		tools, err := client.ListTools(check, nil)
		if err != nil {
			return fmt.Errorf("MCP tools/list: %w", err)
		}
		if len(tools.Tools) == 0 {
			return errors.New("Host returned no MCP tools")
		}
		if !asJSON {
			fmt.Fprintf(out, "OK  Control identity, HTTP authentication and MCP discovery (%d tools)\n", len(tools.Tools))
		}
	}
	return printHostReports(out, []hostView{view}, asJSON)
}

// Restart never takes down live Sessions. Wait for the reviewed instance to
// release the listener and fail closed if another process has taken its place.
func stopEmptyHost(ctx context.Context, endpoint string) error {
	view, err := inspectHost(ctx, endpoint)
	if err != nil {
		return err
	}
	if len(view.Sessions) != 0 {
		return errors.New("restart requires an empty Host; review the Sessions with mcp status first")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	_, err = localHostRequest(ctx, view.Record.Address, sshSetupMessage{Kind: "host-stop", MCPPath: view.Record.Path, View: &view})
	if err != nil {
		return err
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for Host shutdown: %w", ctx.Err())
		case <-ticker.C:
			current, err := inspectHost(ctx, endpoint)
			if hostConnectionRefused(err) {
				return nil
			}
			if err == nil && current.Record.Instance != view.Record.Instance {
				return errors.New("Host changed during restart; verify with mcp status")
			}
		}
	}
}

func (r sessionRuntime) summary() string {
	state := r.Reason
	if r.Busy && r.Terminals > 0 {
		state += " (active work)"
	}
	if r.Remaining != nil {
		state = fmt.Sprintf("idle %ds left", *r.Remaining)
	}
	return fmt.Sprintf("terminals %d  Keep %s  %s", r.Terminals, onOff(r.Kept), state)
}
