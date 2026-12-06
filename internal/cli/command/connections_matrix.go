package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

// connectionInventory keeps immutable configuration and Host snapshots alongside
// the displayed rows. A matching endpoint is insufficient evidence of identity.
type connectionInventory struct {
	defaults config.UserDefaults
	serial   config.ProfileList[config.SerialConnection]
	ssh      config.ProfileList[config.SSHConnection]
	devices  []serialtransport.Port
	sessions []mcpListedSession
	channels []config.SavedChannel
	host     string
	queryErr error
	scanErr  error
}

func (s connectionInventory) page(endpoint string, long bool, transports, kinds map[string]bool) interactive.Page {
	p := interactive.Page{Title: "Connections", Scope: s.host, Prompt: "ChannelTerm:connections> ", RowDefault: "connect, attach, inspect a Channel or create a profile from a port",
		EmptyMessage: "No resources to display. Check the selected filters, connect a serial device or save a Serial or SSH profile.",
		Fields:       []interactive.Field{{Label: "Kind"}, {Label: "Name"}, {Label: "Protocol"}, {Label: "Endpoint"}, {Label: "Session"}, {Label: "State"}},
		RowActions:   []interactive.Field{{Key: "i", Label: "Details", Kind: interactive.ActionField}},
		Actions:      append([]interactive.Field{{Key: "s", Label: "Serial profiles", Kind: interactive.ActionField}, {Key: "h", Label: "SSH profiles", Kind: interactive.ActionField}, {Key: "c", Label: "Channels", Kind: interactive.ActionField}, {Key: "a", Label: "Sessions", Kind: interactive.ActionField}}, matrixNavigation()...)}
	if long {

		p.Fields = append(p.Fields, interactive.Field{Label: "Stable ID"})
	}

	add := func(key, kind, name, protocol, addr, ref, state, id string) {

		switch strings.ToLower(protocol) {
		case "serial":
			protocol = "Serial"
		case "ssh":
			protocol = "SSH"
		}
		cells := []string{kind, name, protocol, addr, ref, state}
		if long {
			cells = append(cells, id)
		}
		row := interactive.Row{ID: key, Cells: cells}
		switch kind {
		case "Profile":
			row.Unavailable = []string{"a"}
		case "Device":
			row.Unavailable = []string{"e"}
		default:
			row.Unavailable = []string{"a", "e"}
		}
		p.Rows = append(p.Rows, row)
	}
	for _, v := range s.serial.Connections {
		ref, state := "-", "Unknown"
		if s.host == "Host: Online" {
			ref, state = profileUsage(resolvedOrigin(s.defaults, v), s.sessions)
		}
		add("serial:"+v.ID, "Profile", v.Name, "Serial", v.Port, ref, state, v.ID)
	}
	for _, v := range s.ssh.Connections {
		ref, state := "-", "Unknown"
		if s.host == "Host: Online" {
			ref, state = profileUsage(resolvedOrigin(s.defaults, v), s.sessions)
		}
		add("ssh:"+v.ID, "Profile", v.Name, "SSH", sshProfileEndpoint(s.defaults, v), ref, state, v.ID)
	}
	for _, v := range s.channels {
		add("channel:"+v.ID, "Channel", v.Name, v.Backend, channelTarget(v), "-", "Saved", v.ID)
	}
	for _, v := range s.sessions {
		state := v.State
		if v.Lease != nil {
			state += " | " + v.Lease.Type
		}
		name := v.Label
		if v.Binding != nil {
			name = bindingLabel(v)
		}
		add("session:"+v.ID+"\x00"+v.Generation, "Session", name, v.Transport, v.Endpoint, v.Reference, state, v.ID)
	}
	for _, v := range s.devices {
		add("port:"+v.Name, "Device", v.Product, "Serial", v.Name, "-", "Found", "-")
	}
	discovered := strconv.Itoa(len(s.devices))
	if s.scanErr != nil {
		discovered = "Unknown"
	}
	active := "Unknown"
	if s.host == "Host: Online" {
		active = strconv.Itoa(len(s.sessions))
	}
	count := func(kind, protocol string, n int, unit string) string {
		if !allowsListKind(kinds, kind) || protocol != "" && !allowsListTransport(transports, protocol) {
			return "Not queried"
		}
		return strconv.Itoa(n) + " " + unit
	}
	serial := count("profile", "serial", len(s.serial.Connections), "saved profiles")
	if allowsListKind(kinds, "device") && allowsListTransport(transports, "serial") {
		serial = discovered + " discovered"
		if allowsListKind(kinds, "profile") {
			serial += ", " + strconv.Itoa(len(s.serial.Connections)) + " saved profiles"
		}
	}
	if s.host == "Host: Not queried" {
		active = "Not queried"
	}
	p.Summary = fmt.Sprintf("Serial: %s\nSSH: %s | Channels: %s | Sessions: %s", serial, count("profile", "ssh", len(s.ssh.Connections), "saved profiles"), count("channel", "", len(s.channels), "saved"), active)
	if s.scanErr != nil {
		p.Summary += "\nSerial discovery unavailable: " + interactive.CellText(s.scanErr.Error())
	}
	if len(s.serial.Connections)+len(s.ssh.Connections) > 0 {
		p.RowActions = append(p.RowActions, interactive.Field{Key: "e", Label: "Edit saved profile", Kind: interactive.ActionField})
	}
	if len(s.devices) > 0 {
		p.RowActions = append(p.RowActions, interactive.Field{Key: "a", Label: "Create profile", Kind: interactive.ActionField})
	}
	p.Scope = inventoryScope(s.host, endpoint)
	if long {
		p.Scope += " | " + publicHostLocation(endpoint)
	}

	return p
}

func sshProfileEndpoint(d config.UserDefaults, v config.SSHConnection) string {
	settings, _ := config.ResolveSSHSettings(d.SSH.Defaults.SSHSettings, v.SSHSettings, config.SSHSettings{})
	return v.User + "@" + net.JoinHostPort(v.Host, strconv.Itoa(*settings.Port))
}

// A recorded opener ID can identify a candidate row, but can never substitute
// for checking the observed protocol, actual endpoint and exact live receipt.
func reviewProfileSession(origin config.ProfileOrigin, protocol, target string, rows []mcpListedSession) (*mcpListedSession, error) {
	var match *mcpListedSession
	for i := range rows {
		live := &rows[i]
		if live.State != "open" || live.ProfileOrigin == "" || live.ProfileOrigin.ID() != origin.ID() {
			continue
		}
		same := target == live.Endpoint
		if protocol == "serial" {
			same = serialtransport.PortNameKey(target) == serialtransport.PortNameKey(live.Endpoint)
		}
		if !same || live.Transport != protocol || live.ProfileOrigin != origin {
			return nil, errors.New("saved settings changed or the observed endpoint differs; select a live Session row to attach or release it before opening new settings")
		}
		if match != nil {
			return nil, errors.New("multiple active Sessions; select the intended live Session row")
		}
		match = live
	}
	return match, nil
}

var errOpenFromAttachment = errors.New("to open a new terminal, use the standalone serial or ssh command; this menu can switch to an existing Session")

func showConnections(ctx context.Context, c matrixConsole, input io.Reader, endpoint, path string, long, noMCP, existing bool, transports, kinds map[string]bool, sources listSources) error {
	var hadHost, hadScan bool
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		var snapshot connectionInventory
		var err error
		if allowsListKind(kinds, "profile") || allowsListKind(kinds, "session") {
			snapshot.defaults, err = config.ReadDefaults(path)
			if err != nil {
				return false, err
			}
		}
		if allowsListKind(kinds, "profile") {
			if allowsListTransport(transports, "serial") {
				snapshot.serial, err = config.SerialStore(path).List()
				if err != nil {
					return false, err
				}
			}
			if allowsListTransport(transports, "ssh") {
				snapshot.ssh, err = config.SSHStore(path).List()
				if err != nil {
					return false, err
				}
			}
		}
		if allowsListKind(kinds, "device") && allowsListTransport(transports, "serial") {
			snapshot.devices, snapshot.scanErr = sources.listPorts()
			if snapshot.scanErr != nil && hadScan {
				return false, snapshot.scanErr
			}
			hadScan = snapshot.scanErr == nil
			snapshot.devices = distinctPorts(snapshot.devices)
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
		}
		if allowsListKind(kinds, "channel") {
			catalog, err := config.DefaultChannelCatalog()
			if err != nil {
				return false, err
			}
			rows, err := catalog.List()
			if err != nil {
				return false, err
			}
			for _, row := range rows {
				if allowsListTransport(transports, row.Backend) {
					snapshot.channels = append(snapshot.channels, row)
				}
			}
		}
		snapshot.host = "Host: Not queried"
		if !noMCP && allowsListKind(kinds, "session") {
			sessions, err := querySessionSnapshot(ctx, endpoint, sources.listSessions)
			if err == nil {
				hadHost = true
				snapshot.host = "Host: Online"
				for _, row := range sessions {
					if allowsListTransport(transports, row.Transport) {
						snapshot.sessions = append(snapshot.sessions, row)
					}
				}
			} else {
				if hadHost {
					return false, err
				}
				snapshot.queryErr = err
				snapshot.host = "Host: " + hostQueryState(err)
				if ctx.Err() != nil {
					return false, ctx.Err()
				}
			}
		}
		page := snapshot.page(endpoint, long, transports, kinds)
		// An existing attachment owns stdin and its authenticated Host client.
		// Secondary pages may edit local profiles or switch that attachment.
		// Starting another terminal here would create a competing input reader.
		attached := c.attachProfile != nil
		if !attached && sources.listPorts != nil {
			c.openDiscovered = func(ctx context.Context, port serialtransport.Port, draft config.SerialConnection, d config.UserDefaults) error {
				return discoveredOpener(input, c.terminalOutput(), path, endpoint, existing, func(context.Context) ([]serialtransport.Port, error) { return sources.listPorts() })(ctx, port, draft, d)
			}
		}
		useSession := func(row mcpListedSession) error {
			if attached {
				return c.attachProfile(ctx, snapshot.defaults, row)
			}
			return openReviewedSession(ctx, input, c.terminalOutput(), path, endpoint, snapshot.defaults, row)
		}
		if attached {
			page.RowDefault = "switch to an open Session"
			page.Actions = append([]interactive.Field{{Key: "s", Label: "Serial profiles", Kind: interactive.ActionField}, {Key: "h", Label: "SSH profiles", Kind: interactive.ActionField}}, matrixNavigation()...)
		}
		if c.prompt != nil {
			canConnect := map[string]bool{}
			for _, live := range snapshot.sessions {
				id := "session:" + live.ID + "\x00" + live.Generation
				canConnect[id] = live.State == "open" && live.ID != "" && live.Generation != "" && live.ID != c.currentSessionID
			}
			profileAvailable := func(origin config.ProfileOrigin, protocol, target string) bool {
				live, err := reviewProfileSession(origin, protocol, target, snapshot.sessions)
				if err != nil {
					return false
				}
				if live == nil {
					return !attached
				}
				return live.ID != c.currentSessionID
			}
			for _, v := range snapshot.serial.Connections {
				canConnect["serial:"+v.ID] = profileAvailable(resolvedOrigin(snapshot.defaults, v), "serial", v.Port)
			}
			for _, v := range snapshot.ssh.Connections {
				canConnect["ssh:"+v.ID] = profileAvailable(resolvedOrigin(snapshot.defaults, v), "ssh", sshProfileEndpoint(snapshot.defaults, v))
			}
			page.RowActions = append(page.RowActions, channelAction("c", "Connect / switch"))
			for i := range page.Rows {
				row := &page.Rows[i]
				if _, target := canConnect[row.ID]; target && !canConnect[row.ID] {
					row.Unavailable = append(row.Unavailable, "", "c")
				} else if !target {
					// A Channel inspects its definition; a port opens a local form.
					row.Unavailable = append(row.Unavailable, "c")
				}
			}
			for _, live := range snapshot.sessions {
				if live.ID != c.currentSessionID {
					continue
				}
				for i := range page.Rows {
					if page.Rows[i].ID == "session:"+live.ID+"\x00"+live.Generation {
						page.Rows[i].Cells[5] += " (Current)"
					}
				}
			}
		}
		page.Actions = append(page.Actions, interactive.Field{Key: "i", Label: "Host details", Kind: interactive.ActionField})
		refresh, err := c.interact(ctx, page, func(c matrixConsole, sel interactive.Selection) (bool, error) {
			if sel.ID != "" && sel.Key == "c" {
				sel.Key = ""
			}
			if sel.ID == "" {
				child := c
				child.nested = true
				switch sel.Key {
				case "i":
					return false, showHostQueryDetails(c, endpoint, snapshot.host, snapshot.queryErr)
				case "s", "h":
					protocol := "serial"
					if sel.Key == "h" {
						protocol = "ssh"
					}
					if attached {
						if protocol == "serial" {
							return true, showProfileList(ctx, c, false, path, config.SerialStore(path), serialProfilePage, nil)
						}
						return true, showProfileList(ctx, c, false, path, config.SSHStore(path), sshProfilePage, nil)
					}
					return true, runProfileListAt(ctx, protocol, []string{"--config", path}, input, c.terminalOutput(), endpoint, existing, true)
				case "a":
					return true, showSessionList(ctx, child, input, endpoint)
				case "c":
					if endpoint != defaultMCPEndpoint {
						return false, errors.New("Channel catalog management uses the default local Host")
					}
					catalog, err := config.DefaultChannelCatalog()
					if err != nil {
						return false, err
					}
					return true, showChannelList(ctx, child, catalog, readChannelStates)
				}
			}
			for _, row := range snapshot.channels {
				if sel.ID == "channel:"+row.ID {
					if sel.Key != "" && sel.Key != "i" {
						return false, errors.New("select a discovered port to create a profile or a saved profile to edit")
					}
					return false, c.details(row)
				}
			}
			for _, v := range snapshot.serial.Connections {
				if sel.ID != "serial:"+v.ID {
					continue
				}
				if sel.Key == "a" {
					return false, errors.New("select a discovered port to create a profile")
				}
				if sel.Key == "i" {
					return false, c.details(v)
				}
				if sel.Key == "e" {
					return profileForm(ctx, c, snapshot.defaults, snapshot.serial, config.SerialStore(path), v.ID)
				}
				if err := verifyProfileSnapshot(path, config.SerialStore(path), snapshot.serial.Revision, snapshot.defaults.Revision); err != nil {
					return false, err
				}
				live, e := reviewProfileSession(resolvedOrigin(snapshot.defaults, v), "serial", v.Port, snapshot.sessions)
				if e != nil {
					return false, e
				}
				if live != nil {
					return true, useSession(*live)
				}
				if attached {
					return false, errOpenFromAttachment
				}
				return true, openSerialProfile(ctx, input, c.terminalOutput(), path, endpoint, existing, snapshot.defaults, snapshot.serial, v.ID)
			}
			for _, v := range snapshot.ssh.Connections {
				if sel.ID != "ssh:"+v.ID {
					continue
				}
				if sel.Key == "a" {
					return false, errors.New("select a discovered port to create a profile")
				}
				if sel.Key == "i" {
					return false, c.details(v)
				}
				if sel.Key == "e" {
					return profileForm(ctx, c, snapshot.defaults, snapshot.ssh, config.SSHStore(path), v.ID)
				}
				if err := verifyProfileSnapshot(path, config.SSHStore(path), snapshot.ssh.Revision, snapshot.defaults.Revision); err != nil {
					return false, err
				}
				live, e := reviewProfileSession(resolvedOrigin(snapshot.defaults, v), "ssh", sshProfileEndpoint(snapshot.defaults, v), snapshot.sessions)
				if e != nil {
					return false, e
				}
				if live != nil {
					return true, useSession(*live)
				}
				if attached {
					return false, errOpenFromAttachment
				}
				return true, openSSHProfile(ctx, input, c.terminalOutput(), path, endpoint, existing, snapshot.defaults, snapshot.ssh, v.ID)
			}
			for _, row := range snapshot.sessions {
				if sel.ID != "session:"+row.ID+"\x00"+row.Generation {
					continue
				}
				if sel.Key == "i" {
					return false, c.details(row)
				}
				if sel.Key != "" && sel.Key != "i" {
					return false, errors.New("select a saved profile or a discovered port")
				}
				if row.ID == "" || row.Generation == "" {
					return false, errSessionListChanged
				}
				return true, useSession(row)
			}
			for _, port := range snapshot.devices {
				if sel.ID != "port:"+port.Name {
					continue
				}
				if sel.Key == "i" {
					return false, c.details(port)
				}
				if sel.Key != "" && sel.Key != "a" {
					return false, errors.New("use the row number followed by a to create a profile")
				}
				settings, err := config.ReadSerialSnapshot(path)
				if err != nil {
					return false, err
				}
				return editDiscoveredPort(ctx, c, path, settings, port, config.SerialConnection{Port: port.Name}, sel.Key == "")
			}
			return false, errors.New("target unavailable; refresh")
		})
		if c.prompt == nil {
			return false, errors.Join(err, snapshot.scanErr)
		}
		return refresh, err
	})
}

func openReviewedSession(ctx context.Context, input io.Reader, out io.Writer, path, endpoint string, d config.UserDefaults, row mcpListedSession) error {
	view := flag.NewFlagSet("view", flag.ContinueOnError)
	display, err := defineTerminalFlags(view).display(view, d.Terminal, new(true))
	if err != nil {
		return err
	}
	display.configPath = path
	factory := func(ctx context.Context, endpoint, ref string) (attachSession, error) {
		return attachReviewedTarget(ctx, endpoint, "session_id", ref, &row)
	}
	return runAttachedSession(ctx, endpoint, row.Reference, display, input, out, factory, nil, nil)
}

func editDiscoveredPort(ctx context.Context, c matrixConsole, path string, settings config.SerialSnapshot, port serialtransport.Port, draft config.SerialConnection, review bool) (bool, error) {
	var connect func(config.SerialConnection) error
	if review && c.openDiscovered != nil {
		connect = func(v config.SerialConnection) error {
			return c.connectDiscovered(ctx, path, settings.Defaults, settings.Profiles.Revision, port, v)
		}
	}
	return editProfileDraft(ctx, c, settings.Defaults, settings.Profiles, config.SerialStore(path), "", draft, connect)
}

func (c matrixConsole) connectDiscovered(ctx context.Context, path string, defaults config.UserDefaults, revision string, port serialtransport.Port, draft config.SerialConnection) error {
	if err := verifyProfileSnapshot(path, config.SerialStore(path), revision, defaults.Revision); err != nil {
		return err
	}
	c.terminalOutput()
	return c.openDiscovered(ctx, port, draft, defaults)
}

func verifyProfileSnapshot[T config.SerialConnection | config.SSHConnection](path string, store config.ProfileStore[T], wantProfiles, wantDefaults string) error {
	current, err := store.List()
	if err != nil {
		return err
	}
	d, err := config.ReadDefaults(path)
	if err != nil {
		return err
	}
	if current.Revision != wantProfiles || d.Revision != wantDefaults {
		return fmt.Errorf("%w. Enter r to refresh and review the connection settings", config.ErrRevisionConflict)
	}
	return nil
}

func discoveredOpener(input io.Reader, output io.Writer, path, endpoint string, existing bool, scan func(context.Context) ([]serialtransport.Port, error)) func(context.Context, serialtransport.Port, config.SerialConnection, config.UserDefaults) error {
	return func(ctx context.Context, selected serialtransport.Port, draft config.SerialConnection, defaults config.UserDefaults) error {
		if !isLocalMCPEndpoint(endpoint) {
			return errors.New("opening a local port requires a local Host")
		}
		ports, err := scan(ctx)
		if err != nil {
			return err
		}
		found := false
		for _, port := range ports {
			if serialtransport.SamePortName(port.Name, draft.Port) {
				if serialtransport.SamePortName(selected.Name, draft.Port) && selected.DeviceMetadata != port.DeviceMetadata {
					return errors.New("discovered device changed; refresh and review the port")
				}
				found = true
				break
			}
		}
		if !found {
			return errors.New("port no longer discovered; refresh and review the device")
		}
		p, _, err := (config.SerialSnapshot{Defaults: defaults}).ResolveConnection("", config.SerialOverrides{Port: &draft.Port, BaudRate: draft.BaudRate, DataBits: draft.DataBits, Parity: draft.Parity, StopBits: draft.StopBits, FlowControl: draft.FlowControl, Wake: draft.Wake})
		if err != nil {
			return err
		}
		p.Display, _ = config.ResolveDisplaySettings(defaults.Terminal, draft.Display, config.DisplaySettings{})
		view := flag.NewFlagSet("view", flag.ContinueOnError)
		display, err := defineTerminalFlags(view).display(view, p.Display, new(true))
		if err != nil {
			return err
		}
		display.configPath, display.protocol = path, "serial"
		return runSharedSerial(ctx, endpoint, existing, p, "", display, input, output, newMCPAttachSession, nil)
	}
}
