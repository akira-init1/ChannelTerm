package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"golang.org/x/term"
)

// matrixConsole owns local line input only while an external management page
// is active. An attached terminal supplies its own input dispatcher.
type matrixConsole struct {
	review           *matrixReview
	parent           *matrixReview
	reload           *matrixReload
	region           *matrixRegion
	nested           bool
	attachProfile    func(context.Context, config.UserDefaults, mcpListedSession) error
	scanPorts        func(context.Context) ([]serialtransport.Port, error)
	hostEndpoint     string
	currentSessionID string
	openDiscovered   func(context.Context, serialtransport.Port, config.SerialConnection, config.UserDefaults) error
	profileSessions  func(context.Context) ([]mcpListedSession, error)
	out              io.Writer
	outputTerminal   *os.File
	prompt           func(context.Context, string) (string, error)
	freshLine        func(context.Context, string) (string, error)
	confirm          func(context.Context, string) (bool, error)
}

func standaloneMatrix(input io.Reader, output io.Writer, plain bool) matrixConsole {
	return standaloneMatrixAt(input, output, plain, "")
}
func standaloneMatrixAt(input io.Reader, output io.Writer, plain bool, path string) matrixConsole {
	console := matrixConsole{out: output}
	in, inOK := input.(*os.File)
	out, outOK := output.(*os.File)
	if outOK && out != nil && term.IsTerminal(int(out.Fd())) {
		console.outputTerminal = out
	}
	if plain || !inOK || in == nil || console.outputTerminal == nil || !term.IsTerminal(int(in.Fd())) {
		return console
	}
	console.region = newMatrixRegion(out, output, path, nil)
	var echo io.Writer = output
	if console.region != nil {
		console.out = console.region
		echo = matrixEcho{console.region}
	}
	console.prompt = func(ctx context.Context, prompt string) (string, error) {
		data, err := terminalinput.ReadMatrixLine(ctx, in, echo, prompt)
		return string(data), err
	}
	console.freshLine = func(ctx context.Context, prompt string) (string, error) {
		return terminalinput.ReadFreshMatrixLine(ctx, in, echo, prompt)
	}
	console.confirm = func(ctx context.Context, prompt string) (bool, error) {
		return terminalinput.Confirm(ctx, in, console.out, prompt)
	}
	return console
}

func runProfileList(ctx context.Context, protocol string, args []string, input io.Reader, output io.Writer) error {
	return runProfileListAt(ctx, protocol, args, input, output, defaultMCPEndpoint, false, false)
}
func runProfileListAt(ctx context.Context, protocol string, args []string, input io.Reader, output io.Writer, endpoint string, existing, nested bool) error {
	flags := flag.NewFlagSet(protocol+" list", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.Usage = func() {
		fmt.Fprintf(output, "Usage: channelterm %s list [--config PATH] [--plain | --json]\n", protocol)
		flags.PrintDefaults()
	}
	jsonMode := flags.Bool("json", false, "emit a single JSON profile snapshot")
	plain := flags.Bool("plain", false, "print once without prompts")
	path := flags.String("config", "", "global settings path selecting the sibling connections directory")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *plain && *jsonMode {
		return errors.New("list accepts only options; select at most one output mode")
	}
	if *path == "" {
		var err error
		*path, err = config.DefaultPath()
		if err != nil {
			return err
		}
	}
	console := standaloneMatrixAt(input, output, *plain || *jsonMode, *path)
	console.nested = nested
	console.hostEndpoint = endpoint
	if !*jsonMode {
		console.attachProfile = func(ctx context.Context, d config.UserDefaults, live mcpListedSession) error {
			return openReviewedSession(ctx, input, output, *path, endpoint, d, live)
		}
		console.profileSessions = func(parent context.Context) ([]mcpListedSession, error) {
			query, cancel := context.WithTimeout(parent, 2*time.Second)
			defer cancel()
			return listMCPSessions(query, endpoint)
		}
	}
	switch protocol {
	case "serial":
		console.scanPorts = listSerialPorts
		console.openDiscovered = discoveredOpener(input, output, *path, endpoint, existing, console.scanPorts)
		open := func(d config.UserDefaults, rows config.ProfileList[config.SerialConnection], id string) error {
			return openSerialProfile(ctx, input, output, *path, endpoint, existing, d, rows, id)
		}
		return showProfileList(ctx, console, *jsonMode, *path, config.SerialStore(*path), serialProfilePage, open)
	case "ssh":
		store := config.SSHStore(*path)
		open := func(d config.UserDefaults, rows config.ProfileList[config.SSHConnection], id string) error {
			return openSSHProfile(ctx, input, output, *path, endpoint, existing, d, rows, id)
		}
		return showProfileList(ctx, console, *jsonMode, *path, store, sshProfilePage, open)
	default:
		return errors.New("unknown profile protocol")
	}
}

func showProfileList[T config.SerialConnection | config.SSHConnection](ctx context.Context, c matrixConsole, jsonMode bool, path string, store config.ProfileStore[T], build func(config.UserDefaults, config.ProfileList[T]) interactive.Page, open func(config.UserDefaults, config.ProfileList[T], string) error) error {
	// List-local overrides follow the observed port across row reordering.
	// Forget them when the observation disappears or its metadata changes.
	bauds := make(map[serialtransport.Port]int)
	var hadHost, hadCatalog, hadScan bool
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		list, err := store.List()
		if err != nil {
			return false, err
		}
		if jsonMode {
			return false, json.NewEncoder(c.out).Encode(list)
		}
		defaults, err := config.ReadDefaults(path)
		if err != nil {
			return false, err
		}
		page := build(defaults, list)
		catalog, err := config.DefaultChannelCatalog()
		if err != nil {
			return false, err
		}
		channels, catalogErr := catalog.List()
		if catalogErr != nil && hadCatalog {
			return false, catalogErr
		}
		hadCatalog = catalogErr == nil
		addChannelNames(&page, defaults, list, channels)
		var sessions []mcpListedSession
		available := false
		if c.profileSessions != nil {
			sessions, err = c.profileSessions(ctx)
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			if err != nil && hadHost {
				return false, err
			}
			hadHost = err == nil
			available = err == nil
			page.Scope = inventoryScope("Host: Online", c.hostEndpoint)
			if !available {
				page.Scope = inventoryScope("Host: "+hostQueryState(err), c.hostEndpoint)
			}
			addProfileUsage(&page, defaults, list, sessions, err == nil)
		}
		if len(list.Connections) == 0 {
			page.Actions = slices.DeleteFunc(page.Actions, func(f interactive.Field) bool { return f.Key == "da" })
		}
		var ports []serialtransport.Port
		var scanErr error
		if c.scanPorts != nil && page.Prompt == "ChannelTerm:serial> " {
			ports, scanErr = c.scanPorts(ctx)
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			if scanErr != nil && hadScan {
				return false, scanErr
			}
			hadScan = scanErr == nil
			ports = distinctPorts(ports)
			// The OS observation can describe a saved locator, but never identifies
			// its Channel. Keep every CP-ID and runtime registration independent.
			savedPorts := make(map[string]bool, len(list.Connections))
			for _, record := range list.Connections {
				v := any(record).(config.SerialConnection)
				savedPorts[serialtransport.PortNameKey(v.Port)] = true
			}
			var observed []string
			var unsaved []serialtransport.Port
			for _, port := range ports {
				if savedPorts[serialtransport.PortNameKey(port.Name)] {
					observed = append(observed, interactive.CellText(port.Name))
				} else {
					unsaved = append(unsaved, port)
				}
			}
			for port := range bauds {
				if !slices.Contains(unsaved, port) || scanErr != nil {
					delete(bauds, port)
				}
			}
			addSerialDiscovery(&page, defaults, len(list.Connections), unsaved, bauds, scanErr, available, c.profileSessions != nil)
			if c.openDiscovered != nil {
				page.RowActions = slices.Insert(page.RowActions, 0, interactive.Field{Key: "a", Label: "Connect now", Kind: interactive.ActionField})
			}
			if len(observed) > 0 {
				page.Summary = strings.TrimSpace(page.Summary + "\nOS reports: " + strings.Join(observed, ", "))
			}
			ports = unsaved
		}
		if c.attachProfile != nil && open == nil {
			page.RowDefault = "switch to an available Session"
			for i, record := range list.Connections {
				origin := resolvedOrigin(defaults, record)
				target := page.Rows[i].Cells[1]
				protocol := "serial"
				if ssh, ok := any(record).(config.SSHConnection); ok {
					protocol = "ssh"
					target = sshProfileEndpoint(defaults, ssh)
				}
				live, err := reviewProfileSession(origin, protocol, target, sessions)
				if live == nil || err != nil || live.ID == c.currentSessionID {
					page.Rows[i].Unavailable = append(page.Rows[i].Unavailable, "", "c")
				}
			}
			for i := len(list.Connections); i < len(page.Rows); i++ {
				page.Rows[i].Unavailable = append(page.Rows[i].Unavailable, "", "c")
			}
		}
		if catalogErr != nil {
			page.Summary += "\nChannel catalog unavailable: " + interactive.CellText(catalogErr.Error())
		}
		refresh, err := c.interact(ctx, page, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
			// Connect uses the same reviewed object as the default row action.
			if cmd.Kind == interactive.ActionField && cmd.Key == "c" {
				cmd.Key = ""
			}
			for i, port := range ports {
				if cmd.ID != "port:"+port.Name {
					continue
				}
				draft := config.SerialConnection{Port: port.Name}
				if baud, ok := bauds[port]; ok {
					draft.BaudRate = &baud
				}
				switch cmd.Key {
				case "a":
					return true, c.connectDiscovered(ctx, path, defaults, list.Revision, port, draft)
				case "b":
					if err := modifyDraft(&draft, cmd); err != nil {
						return false, &fieldValueError{err}
					}
					if err := config.SerialStore(path).ValidateDraft(draft); err != nil {
						return false, &fieldValueError{err}
					}
					if draft.BaudRate == nil {
						delete(bauds, port)
					} else {
						bauds[port] = *draft.BaudRate
					}
					return true, nil
				case "n":
					if catalogErr != nil {
						return false, catalogErr
					}
					return nameProfileChannel(ctx, c, path, defaults, list, store, any(draft).(T), &port, catalog, channels, cmd)
				case "e", "":
					settings := config.SerialSnapshot{Defaults: defaults, Profiles: any(list).(config.ProfileList[config.SerialConnection])}
					_, err := editDiscoveredPort(ctx, c, path, settings, port, draft, cmd.Key == "")
					return true, err // Rescan on return, including Esc.
				default:
					return false, fmt.Errorf("discovered device; use %de to review a new profile", len(list.Connections)+i+1)
				}
			}
			if cmd.Key == "a" && cmd.ID != "" && page.Prompt == "ChannelTerm:serial> " {
				cmd.Key = ""
			}
			if cmd.Key == "n" && cmd.ID != "" {
				if catalogErr != nil {
					return false, catalogErr
				}
				entry, err := store.Select(list, cmd.ID, false)
				if err != nil {
					return false, err
				}
				return nameProfileChannel(ctx, c, path, defaults, list, store, entry, nil, catalog, channels, cmd)
			}
			if cmd.Key == "" && cmd.ID != "" {
				if err := verifyProfileSnapshot(path, store, list.Revision, defaults.Revision); err != nil {
					return false, err
				}
				if c.attachProfile != nil {
					entry, err := store.Select(list, cmd.ID, false)
					if err != nil {
						return false, err
					}
					var target, protocol string
					switch v := any(entry).(type) {
					case config.SerialConnection:
						protocol, target = "serial", v.Port
					case config.SSHConnection:
						protocol, target = "ssh", sshProfileEndpoint(defaults, v)
					}
					live, err := reviewProfileSession(resolvedOrigin(defaults, entry), protocol, target, sessions)
					if err != nil {
						return false, err
					}
					if live != nil {
						c.terminalOutput()
						return true, c.attachProfile(ctx, defaults, *live)
					}
				}
				if open == nil {
					return false, errOpenFromAttachment
				}
				c.terminalOutput()
				return true, open(defaults, list, cmd.ID)
			}
			if cmd.Key == "i" {
				p, err := store.Select(list, cmd.ID, false)
				if err != nil {
					return false, err
				}
				fmt.Fprintf(c.out, "%s (protocol default: %s)\n", interactive.CellText(cmd.ID), profileDefault(cmd.ID, list.DefaultID))
				for _, live := range sessions {
					if live.ProfileOrigin.ID() == cmd.ID {
						fmt.Fprintf(c.out, "Opened as %s on %s\n", interactive.CellText(live.Reference), interactive.CellText(live.Endpoint))
						if live.SerialWire != "" {
							fmt.Fprintf(c.out, "Wire (baud/data/parity/stop/flow): %s\n", interactive.CellText(live.SerialWire))
						}
					}
				}
				return false, c.details(p)
			}
			changed, err := profileCommand(ctx, c, defaults, list, store, cmd)
			if errors.Is(err, config.ErrRevisionConflict) {
				return false, fmt.Errorf("%w. Enter r to refresh, review the new values and submit your change again", err)
			}
			if changed && err == nil {
				if cmd.ID != "" && cmd.Key == "b" && cmd.Assigned {
					for _, row := range page.Rows {
						if row.ID == cmd.ID {
							fmt.Fprintf(c.out, "[ChannelTerm] Baud rate saved: %s -> %s. Applies to the next connection.\n", interactive.CellText(row.Cells[2]), interactive.CellText(cmd.Value))
							break
						}
					}
				} else {
					c.saved("Saved profile configuration for the next connection.")
				}
			}
			return changed || (cmd.Key == "e" && page.Prompt == "ChannelTerm:serial> "), err
		})
		if c.prompt == nil {
			return false, errors.Join(err, scanErr, catalogErr)
		}
		return refresh, err
	})
}

func resolvedOrigin[T config.SerialConnection | config.SSHConnection](d config.UserDefaults, p T) config.ProfileOrigin {
	switch v := any(p).(type) {
	case config.SerialConnection:
		v.SerialSettings, _ = config.ResolveSerialSettings(d.Serial.Defaults, v.SerialSettings, config.SerialSettings{})
		return v.Origin()
	case config.SSHConnection:
		v.SSHSettings, _ = config.ResolveSSHSettings(d.SSH.Defaults.SSHSettings, v.SSHSettings, config.SSHSettings{})
		return v.Origin()
	}
	return ""
}

func profileUsage(want config.ProfileOrigin, sessions []mcpListedSession) (string, string) {
	var refs []string
	state := "Saved"
	for _, live := range sessions {
		if live.State != "open" || want.ID() == "" || live.ProfileOrigin.ID() != want.ID() {
			continue
		}
		refs = append(refs, live.Reference)
		if live.ProfileOrigin != want {
			state = "Settings changed"
		} else if state == "Saved" {
			state = "Open"
		}
	}
	if len(refs) == 0 {
		return "-", state
	}
	return strings.Join(refs, ", "), state
}

func addProfileUsage[T config.SerialConnection | config.SSHConnection](p *interactive.Page, d config.UserDefaults, list config.ProfileList[T], sessions []mcpListedSession, available bool) {
	p.Fields = append(p.Fields, interactive.Field{Label: "Session"}, interactive.Field{Label: "State"})
	for i, v := range list.Connections {
		ref, state := profileUsage(resolvedOrigin(d, v), sessions)
		if !available {
			ref = "Unknown"
		}
		p.Rows[i].Cells = append(p.Rows[i].Cells, ref, state)
	}
}

func profilePage(protocol, title, revision string, properties []profileProperty) interactive.Page {
	page := interactive.Page{Title: title, Scope: "Saved settings", RowDefault: "connect", Prompt: "ChannelTerm:" + protocol + "> ", Revision: revision,
		RowActions: []interactive.Field{{Key: "c", Label: "Connect", Kind: interactive.ActionField}, {Key: "e", Label: "Edit", Kind: interactive.ActionField}, {Key: "d", Label: "Delete", Sensitive: true, Kind: interactive.ActionField}, {Key: "m", Label: "Make default", Kind: interactive.ActionField}, {Key: "i", Label: "Details", Kind: interactive.ActionField}},
		Actions:    []interactive.Field{{Key: "da", Label: "Delete all saved profiles", Sensitive: true, Kind: interactive.ActionField}, {Key: "r", Label: "Refresh", Kind: interactive.ActionField}, {Key: "?", Label: "Help", Kind: interactive.ActionField}, {Key: "q", Label: "Quit", Kind: interactive.ActionField}},
	}
	for _, f := range properties {
		page.Fields = append(page.Fields, f.field())
	}

	page.Fields[0] = interactive.Field{Key: "n", Label: "Channel", Kind: interactive.Value, ExampleValue: "DebugBoard"}
	return page
}

func profileDefault(id, selected string) string {
	if id == selected {
		return "Yes"
	}
	return "-"
}

func serialProfilePage(d config.UserDefaults, list config.ProfileList[config.SerialConnection]) interactive.Page {
	p := profilePage("serial", "Serial Connections", list.Revision, serialProperties[:3])
	p.EmptyMessage = "No saved Serial profiles. Connect a device and refresh."

	for _, v := range list.Connections {
		settings, _ := config.ResolveSerialSettings(d.Serial.Defaults, v.SerialSettings, config.SerialSettings{})
		p.Rows = append(p.Rows, interactive.Row{ID: v.ID, Cells: []string{"Unbound", v.Port, strconv.Itoa(*settings.BaudRate)}})
	}
	return p
}

func sshProfilePage(d config.UserDefaults, list config.ProfileList[config.SSHConnection]) interactive.Page {
	p := profilePage("ssh", "SSH Connections", list.Revision, sshProperties[:4])
	p.Actions = slices.Insert(p.Actions, 0, interactive.Field{Key: "a", Label: "Add", Kind: interactive.ActionField})
	p.EmptyMessage = "No saved SSH profiles. Use Add to save a login for a future connection."
	for _, v := range list.Connections {
		settings, _ := config.ResolveSSHSettings(d.SSH.Defaults.SSHSettings, v.SSHSettings, config.SSHSettings{})
		p.Rows = append(p.Rows, interactive.Row{ID: v.ID, Cells: []string{"Unbound", v.User, v.Host, strconv.Itoa(*settings.Port)}})
	}
	return p
}

func openSerialProfile(ctx context.Context, input io.Reader, output io.Writer, path, endpoint string, existing bool, d config.UserDefaults, rows config.ProfileList[config.SerialConnection], id string) error {
	if !isLocalMCPEndpoint(endpoint) {
		return errors.New("opening a serial target requires a local Host endpoint")
	}
	p, _, err := (config.SerialSnapshot{Defaults: d, Profiles: rows}).ResolveConnection(id, config.SerialOverrides{})
	if err != nil {
		return err
	}
	view := flag.NewFlagSet("view", flag.ContinueOnError)
	display, err := defineTerminalFlags(view).display(view, p.Display, new(true))
	display.configPath, display.protocol, display.profileID, display.origin = path, "serial", p.ID, p.Origin()
	if err != nil {
		return err
	}
	return runSharedSerial(ctx, endpoint, existing, p, "", display, input, output, newMCPAttachSession, nil)
}
func openSSHProfile(ctx context.Context, input io.Reader, output io.Writer, path, endpoint string, existing bool, d config.UserDefaults, rows config.ProfileList[config.SSHConnection], id string) error {
	store := config.SSHStore(path)
	selected, err := store.Select(rows, id, false)
	if err != nil {
		return err
	}
	p, display, _, err := config.ResolveSSHSelection(d, selected, "", "", config.SSHSettings{})
	if err != nil {
		return err
	}
	args := []string{"--config", path}
	if existing {
		args = append(args, "--endpoint", endpoint)
	}
	return runSSHShell(ctx, args, input, output, nil, defaultMCPListen, &reviewedSSH{profile: p, display: display})
}

func distinctPorts(rows []serialtransport.Port) []serialtransport.Port {
	seen := map[string]bool{}
	var ports []serialtransport.Port
	for _, port := range rows {
		key := serialtransport.PortNameKey(port.Name)
		if key != "" && !seen[key] {
			seen[key] = true
			ports = append(ports, port)
		}
	}
	return ports
}

func addSerialDiscovery(p *interactive.Page, d config.UserDefaults, saved int, ports []serialtransport.Port, bauds map[serialtransport.Port]int, scanErr error, online, hasUsage bool) {
	p.RowDefault = "connect or review a discovered port"
	if scanErr != nil {
		p.Summary = "Serial discovery unavailable: " + interactive.CellText(scanErr.Error())
		p.EmptyMessage = "No saved Serial profiles. Check device enumeration and refresh."
	} else if len(ports) == 0 {
		p.EmptyMessage = "No serial ports discovered. No saved Serial profiles. Connect a device and refresh."
	}
	if len(ports) == 0 {
		return
	}
	if saved == 0 {
		p.Fields = []interactive.Field{{Key: "n", Label: "Channel", Kind: interactive.Value, ExampleValue: "IMX6ULL"}, {Label: "Device"}, {Label: "Port"}, serialWireFields[0].field()}
		if hasUsage {
			p.Fields = append(p.Fields, interactive.Field{Label: "Session"}, interactive.Field{Label: "State"})
		}
		p.RowActions = []interactive.Field{{Key: "c", Label: "Review connection", Kind: interactive.ActionField}, {Key: "e", Label: "Edit draft", Kind: interactive.ActionField}}
		p.Summary = fmt.Sprintf("No saved Serial profiles. Discovered ports: %d.", len(ports))
	} else {
		p.Summary = "* Default baud for a new connection."
	}

	base, _ := config.ResolveSerialSettings(d.Serial.Defaults, config.SerialSettings{}, config.SerialSettings{})
	for _, port := range ports {
		baud := strconv.Itoa(*base.BaudRate)
		if override, ok := bauds[port]; ok {
			baud = strconv.Itoa(override)
		} else if saved > 0 {
			baud += "*"
		}
		cells := []string{"Unbound", port.Product, port.Name, baud}
		if saved > 0 {
			cells = []string{"Unbound", port.Name, baud}
			if len(p.Fields) > 3 && p.Fields[3].Label == "Profile" {
				cells = append(cells, "-")
			}
		}
		if hasUsage {
			ref := "-"
			if !online {
				ref = "Unknown"
			}
			cells = append(cells, ref, "Found")
		}
		p.Rows = append(p.Rows, interactive.Row{ID: "port:" + port.Name, Label: port.Name, Cells: cells, Unavailable: []string{"p", "i", "d", "m"}})
	}
}
