package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"golang.org/x/term"
)

type hostSession struct {
	ID       string
	Metadata session.SessionMetadata
	Baud     int
}

type hostView struct {
	Runtime  *hostRuntimeInfo
	Record   hostRecord
	Sessions []hostSession
}

func snapshotHost(r hostRecord, a *app.Application) hostView {
	view := hostView{Record: r}
	for _, info := range a.ListSessions() {
		item := hostSession{ID: info.ID, Metadata: info.Metadata}
		if info.Metadata.Transport == "serial" {
			item.Baud, _ = a.SerialBaudRate(info.ID)
		}
		view.Sessions = append(view.Sessions, item)
	}
	slices.SortFunc(view.Sessions, func(a, b hostSession) int { return strings.Compare(a.ID, b.ID) })
	return view
}

func (v hostView) match(identifier string) (hostSession, bool) {
	for _, item := range v.Sessions {
		if identifier == item.ID || identifier == item.Metadata.Reference {
			return item, true
		}
	}
	return hostSession{}, false
}

// Check the reviewed identity at the receiving end. The private protocol uses
// distinct verbs so a legacy peer can never mistake a probe for a shutdown.
func manageHostRequest(a *app.Application, r hostRecord, req sshSetupMessage) sshSetupMessage {
	changed := sshSetupMessage{Kind: "error", Error: "Host or sessions changed; review the current list and retry"}
	if r.Instance == "" || !sameMCPPath(r.Path, req.MCPPath) {
		return changed
	}
	view := snapshotHost(r, a)
	if req.Kind == "host-info" {
		return sshSetupMessage{Kind: "ok", View: &view}
	}
	if req.View == nil || req.View.Record != r {
		return changed
	}
	switch req.Kind {
	case "host-close":
		old, ok := req.View.match(req.SessionID)
		current, found := view.match(req.SessionID)
		if !ok || !found || old != current || current.ID != req.SessionID {
			return changed
		}
		if _, err := a.CloseSession(current.ID); err != nil {
			return sshSetupMessage{Kind: "error", Error: err.Error()}
		}
	case "host-stop":
		if !slices.Equal(view.Sessions, req.View.Sessions) {
			return changed
		}
		expected := make(map[string]session.SessionMetadata, len(view.Sessions))
		for _, item := range view.Sessions {
			expected[item.ID] = item.Metadata
		}
		if !a.BeginShutdown(expected) {
			return changed
		}
	default:
		return changed
	}
	return sshSetupMessage{Kind: "ok"}
}

func runClose(ctx context.Context, args []string, input io.Reader, out io.Writer) error {
	return runSessionCommand(ctx, "close", args, input, out)
}

func runSessionCommand(ctx context.Context, action string, args []string, input io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	fs.SetOutput(out)
	endpoint := hostEndpointFlag(fs, "local Host to manage")
	fs.Usage = func() {
		fmt.Fprintf(out, "Usage: channelterm %s SESSION [--endpoint ADDRESS]\n", action)
		if action != "close" {
			fmt.Fprintln(out, "Set or clear temporary retention for one open Session on the selected local Host.")
			if action == "unkeep" {
				fmt.Fprintln(out, "After the last window leaves, removing Keep at zero delay can interrupt active work immediately.")
			}
			fs.PrintDefaults()
			return
		}
		fmt.Fprintln(out, "Close one shared Session for all its clients. Specify the Host in scripts with multiple Hosts.")
		fs.PrintDefaults()
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = append(append([]string{}, args[1:]...), args[0])
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 || strings.TrimSpace(fs.Arg(0)) == "" {
		return errors.New(action + " requires one shared Session ID or reference")
	}
	if action != "close" {
		view, err := inspectHost(ctx, *endpoint)
		if err != nil {
			return err
		}
		item, ok := view.match(strings.TrimSpace(fs.Arg(0)))
		if !ok {
			return errors.New("Session not found on selected Host")
		}
		if err := changeSession(ctx, view, item.ID, action); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s  Keep %s\n", item.description(), onOff(action == "keep"))
		return nil
	}
	return manageLocalHost(ctx, strings.TrimSpace(fs.Arg(0)), *endpoint, flagWasProvided(fs, "endpoint"), input, out)
}

func (s hostSession) description() string {
	m := s.Metadata
	text := m.Reference + "  " + m.Endpoint
	if m.Label != "" {
		text += "  " + m.Label
	}
	if s.Baud > 0 {
		text += "  " + strconv.Itoa(s.Baud)
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

func printHostSummary(out io.Writer, n int, v hostView) {
	serial, ssh := 0, 0
	for _, s := range v.Sessions {
		switch s.Metadata.Transport {
		case "serial":
			serial++
		case "ssh":
			ssh++
		}
	}
	fmt.Fprintf(out, "%d  %s  serial %d  SSH %d  total %d\n", n, v.Record.endpoint(), serial, ssh, len(v.Sessions))
}

type hostPrompt func(string) (string, error)

func selectHost(hosts []hostView, target string, explicit bool, discoveryErr error, out io.Writer, ask hostPrompt) (hostView, error) {
	var choices []hostView
	stop := target == ""
	for _, h := range hosts {
		if stop {
			printHostSummary(out, len(choices)+1, h)
		} else if item, found := h.match(target); found {
			fmt.Fprintf(out, "%d  %s  %s\n", len(choices)+1, h.Record.endpoint(), item.description())
		} else {
			continue
		}
		choices = append(choices, h)
	}
	var empty hostView
	action := "mcp --stop"
	if !stop {
		action = "close " + target
	}
	example := "37999"
	if len(choices) > 0 {
		example = endpointArgument(choices[0].Record.endpoint())
	}
	retry := "specify the intended Host, e.g. channelterm " + action + " --endpoint " + example
	if discoveryErr != nil {
		return empty, fmt.Errorf("Host discovery incomplete; %s: %w", retry, discoveryErr)
	}
	if len(hosts) == 0 {
		return empty, errors.New("no local managed Host found; check the running Host and its --endpoint")
	}
	if len(choices) == 0 {
		return empty, fmt.Errorf("shared Session %q not found on the selected Host(s); check channelterm list --kind session", target)
	}
	confirm := !explicit && (len(hosts) > 1 || hosts[0].Record.endpoint() != configuredHostEndpoint())
	if confirm && ask == nil {
		return empty, errors.New(retry)
	}
	selected := choices[0]
	if confirm && (!stop || len(hosts) > 1) {
		kind := "session to close"
		if stop {
			kind = "Host to stop"
		}
		answer, err := ask(fmt.Sprintf("Select a %s [1-%d, q to cancel] ", kind, len(choices)))
		if err != nil {
			return empty, err
		}
		index, err := strconv.Atoi(strings.TrimSpace(answer))
		if err != nil || index < 1 || index > len(choices) {
			return empty, errors.New("cancelled; no changes made")
		}
		selected = choices[index-1]
	}
	if stop {
		for _, item := range selected.Sessions {
			fmt.Fprintln(out, "  "+item.description())
		}
		if confirm {
			answer, err := ask("Stop " + selected.Record.endpoint() + " and all its sessions? [y/N] ")
			if err != nil {
				return empty, err
			}
			if !strings.EqualFold(strings.TrimSpace(answer), "y") {
				return empty, errors.New("cancelled; no changes made")
			}
		}
	}
	return selected, nil
}

func manageLocalHost(ctx context.Context, target, endpoint string, explicit bool, input io.Reader, out io.Writer) error {
	var hosts []hostView
	var discoveryErr error
	if explicit {
		view, err := inspectHost(ctx, endpoint)
		if err != nil {
			return fmt.Errorf("cannot verify %s: %w", endpoint, err)
		}
		hosts = []hostView{view}
	} else {
		hosts, discoveryErr = discoverHosts(ctx)
	}
	var ask hostPrompt
	if file, ok := input.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		ask = func(prompt string) (string, error) {
			line, err := terminalinput.ReadChoice(ctx, file, out, prompt)
			return string(line), err
		}
	}
	selected, err := selectHost(hosts, target, explicit, discoveryErr, out, ask)
	if err != nil {
		return err
	}
	req := sshSetupMessage{Kind: "host-stop", MCPPath: selected.Record.Path, View: &selected}
	message := "Stop requested for Host " + selected.Record.endpoint()
	if target != "" {
		item, _ := selected.match(target)
		req.Kind = "host-close"
		req.SessionID = item.ID
		message = "Closed " + item.description() + " on " + selected.Record.endpoint()
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if _, err := localHostRequest(ctx, selected.Record.Address, req); err != nil {
		return fmt.Errorf("could not confirm operation on %s; recheck the Host before retrying: %w", selected.Record.endpoint(), err)
	}
	_, err = fmt.Fprintln(out, message)
	return err
}

// changeSession uses the reviewed instance and opaque ID, never a row number.
func changeSession(ctx context.Context, v hostView, id, action string) error {
	item, ok := v.match(id)
	if !ok || item.ID != id || (action != "keep" && action != "unkeep" && action != "close") {
		return errors.New("invalid Session selection")
	}
	req := sshSetupMessage{Kind: "host-" + action, MCPPath: v.Record.Path, View: &v, SessionID: id}
	_, err := localHostRequest(ctx, v.Record.Address, req)
	return err
}
