package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"strconv"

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
	host     string
}

func (s connectionInventory) page(endpoint string, long bool) interactive.Page {
	p := interactive.Page{Title: "Connections", Scope: endpoint + " | " + s.host, Prompt: "ChannelTerm:connections> ", RowDefault: "connect or review a discovered port",
		Fields:     []interactive.Field{{Label: "Name"}, {Label: "Protocol"}, {Label: "Endpoint"}, {Label: "Session"}, {Label: "State"}},
		RowActions: []interactive.Field{{Key: "i", Label: "Details", Kind: interactive.ActionField}, {Key: "e", Label: "Edit profile", Kind: interactive.ActionField}},
		Actions:    append([]interactive.Field{{Key: "s", Label: "Serial profiles", Kind: interactive.ActionField}, {Key: "h", Label: "SSH profiles", Kind: interactive.ActionField}, {Key: "c", Label: "Channels", Kind: interactive.ActionField}, {Key: "a", Label: "Sessions", Kind: interactive.ActionField}}, matrixNavigation()...)}
	if long {
		p.Fields = append(p.Fields, interactive.Field{Label: "Stable ID"})
	}
	add := func(key, name, protocol, addr, ref, state, id string) {
		cells := []string{name, protocol, addr, ref, state}
		if long {
			cells = append(cells, id)
		}
		p.Rows = append(p.Rows, interactive.Row{ID: key, Cells: cells})
	}
	for _, v := range s.serial.Connections {
		ref, state := "-", "Unknown"
		if s.host == "Host online" {
			ref, state = profileUsage(resolvedOrigin(s.defaults, v), s.sessions)
		}
		add("serial:"+v.ID, v.Name, "Serial", v.Port, ref, state, v.ID)
	}
	for _, v := range s.ssh.Connections {
		ref, state := "-", "Unknown"
		if s.host == "Host online" {
			ref, state = profileUsage(resolvedOrigin(s.defaults, v), s.sessions)
		}
		add("ssh:"+v.ID, v.Name, "SSH", sshProfileEndpoint(s.defaults, v), ref, state, v.ID)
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
		add("session:"+v.Generation, name, v.Transport, v.Endpoint, v.Reference, state, v.ID)
	}
	for _, v := range s.devices {
		add("port:"+v.Name, v.Product, "Serial", v.Name, "-", "Found", "-")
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
	for {
		var snapshot connectionInventory
		var err error
		if allowsListKind(kinds, "profile") || allowsListKind(kinds, "session") {
			snapshot.defaults, err = config.ReadDefaults(path)
			if err != nil {
				return err
			}
		}
		if allowsListKind(kinds, "profile") {
			if allowsListTransport(transports, "serial") {
				snapshot.serial, err = config.SerialStore(path).List()
				if err != nil {
					return err
				}
			}
			if allowsListTransport(transports, "ssh") {
				snapshot.ssh, err = config.SSHStore(path).List()
				if err != nil {
					return err
				}
			}
		}
		if allowsListKind(kinds, "device") && allowsListTransport(transports, "serial") {
			snapshot.devices, err = sources.listPorts()
			if err != nil {
				return err
			}
		}
		snapshot.host = "Host query disabled"
		if !noMCP && allowsListKind(kinds, "session") {
			sessions, err := sources.listSessions(ctx, endpoint)
			if err == nil {
				snapshot.host = "Host online"
				for _, row := range sessions {
					if allowsListTransport(transports, row.Transport) {
						snapshot.sessions = append(snapshot.sessions, row)
					}
				}
			} else {
				snapshot.host = "Host query failed: " + err.Error()
				if hostListenerRefused(err) {
					snapshot.host = "Host offline"
				}
				if errors.Is(err, context.Canceled) {
					return err
				}
			}
		}
		page := snapshot.page(endpoint, long)
		// An existing attachment owns stdin and its authenticated Host client.
		// Secondary pages may edit local profiles or switch that attachment.
		// Starting another terminal here would create a competing input reader.
		attached := c.attachProfile != nil
		useSession := func(row mcpListedSession) error {
			if attached {
				return c.attachProfile(ctx, snapshot.defaults, row)
			}
			return openReviewedSession(ctx, input, c.out, path, endpoint, snapshot.defaults, row)
		}
		if attached {
			page.RowDefault = "switch to an open Session"
			page.Actions = append([]interactive.Field{{Key: "s", Label: "Serial profiles", Kind: interactive.ActionField}, {Key: "h", Label: "SSH profiles", Kind: interactive.ActionField}}, matrixNavigation()...)
		}
		refresh, err := c.interact(ctx, page, func(sel interactive.Selection) (bool, error) {
			if sel.ID == "" {
				switch sel.Key {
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
					return true, runProfileListAt(ctx, protocol, []string{"--config", path}, input, c.out, endpoint, existing)
				case "a":
					return true, runSessionList(ctx, []string{"--endpoint", endpoint}, input, c.out)
				case "c":
					if endpoint != defaultMCPEndpoint {
						return false, errors.New("Channel catalog management uses the default local Host")
					}
					catalog, err := config.DefaultChannelCatalog()
					if err != nil {
						return false, err
					}
					return true, runChannelList(ctx, nil, input, c.out, catalog)
				}
			}
			for _, v := range snapshot.serial.Connections {
				if sel.ID != "serial:"+v.ID {
					continue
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
				return true, openSerialProfile(ctx, input, c.out, path, endpoint, existing, snapshot.defaults, snapshot.serial, v.ID)
			}
			for _, v := range snapshot.ssh.Connections {
				if sel.ID != "ssh:"+v.ID {
					continue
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
				return true, openSSHProfile(ctx, input, c.out, path, endpoint, existing, snapshot.defaults, snapshot.ssh, v.ID)
			}
			for _, row := range snapshot.sessions {
				if sel.ID != "session:"+row.Generation {
					continue
				}
				if sel.Key == "i" {
					return false, c.details(row)
				}
				if sel.Key == "e" {
					return false, errors.New("select a saved profile to edit")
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
				return draftDiscoveredPort(ctx, c, path, port)
			}
			return false, errors.New("target unavailable; refresh")
		})
		if err != nil || !refresh {
			return err
		}
	}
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

func draftDiscoveredPort(ctx context.Context, c matrixConsole, path string, port serialtransport.Port) (bool, error) {
	d, err := config.ReadDefaults(path)
	if err != nil {
		return false, err
	}
	store := config.SerialStore(path)
	list, err := store.List()
	if err != nil {
		return false, err
	}
	return editProfileDraft(ctx, c, d, list, store, "", config.SerialConnection{Port: port.Name})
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

func showDiscoveredPorts(ctx context.Context, c matrixConsole, path string, scan func(context.Context) ([]serialtransport.Port, error)) error {
	for {
		ports, err := scan(ctx)
		if err != nil {
			return err
		}
		page := interactive.Page{Title: "Discovered serial ports", Scope: "Local operating system", Prompt: "ChannelTerm:ports> ", RowDefault: "create a profile draft",
			Fields:     []interactive.Field{{Label: "Port"}, {Label: "Manufacturer"}, {Label: "Product"}, {Label: "USB serial"}},
			RowActions: []interactive.Field{{Key: "i", Label: "Hardware details", Kind: interactive.ActionField}}, Actions: matrixNavigation()}
		for _, p := range ports {
			page.Rows = append(page.Rows, interactive.Row{ID: p.Name, Cells: []string{p.Name, p.Manufacturer, p.Product, p.USBSerial}})
		}
		refresh, err := c.interact(ctx, page, func(sel interactive.Selection) (bool, error) {
			for _, p := range ports {
				if p.Name == sel.ID {
					if sel.Key == "i" {
						return false, c.details(p)
					}
					return draftDiscoveredPort(ctx, c, path, p)
				}
			}
			return false, errors.New("port unavailable; refresh")
		})
		if err != nil || !refresh {
			return err
		}
	}
}
