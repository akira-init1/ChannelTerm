package command

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/highlight"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"golang.org/x/term"
)

type connectionInfo struct {
	management                          *hostView
	kept                                bool
	reference, target, name             string
	id, endpoint, configPath, transport string
	serial                              *config.SerialProfile
	foreground                          bool
	rename                              func(string) error
	peerIP                              string
	lookupPeer                          func(context.Context) string
	baud                                int
	readBaud                            func(context.Context) (config.SerialProfile, error)
	setBaud                             func(context.Context, int, int) (config.SerialProfile, error)
	encoding                            string
	private                             bool
}

func (info connectionInfo) encodingHint() string {
	if info.encoding == "UTF-8" {
		return ""
	}
	return info.encoding
}

func (info connectionInfo) fields() highlight.StatusFields {
	target := info.target
	if ip := net.ParseIP(info.peerIP); ip != nil {
		user, address, ok := strings.Cut(target, "@")
		_, port, err := net.SplitHostPort(address)
		if ok && err == nil {
			target = user + "@" + net.JoinHostPort(ip.String(), port)
		}
	}
	if info.baud > 0 {
		target += " | " + strconv.Itoa(info.baud)
	}
	if info.kept {
		target += " | KEEP"
	}
	return highlight.StatusFields{
		Label: info.name, Reference: info.reference, Target: target, Private: info.private, Encoding: info.encodingHint(),
	}
}

func (s *mcpAttachSession) connectionInfo(ctx context.Context, endpoint string) connectionInfo {
	info := connectionInfo{transport: s.listed.Transport, id: s.listed.ID, endpoint: endpoint, reference: s.listed.Reference, target: s.listed.Endpoint, name: s.listed.Label}
	if s.management != nil && s.management.Runtime != nil {
		info.management = s.management
		info.kept = s.management.Runtime.Usage[info.id].Kept
	}
	switch s.listed.Transport {
	case "serial":
		details := localConnectionDetails(ctx, endpoint, s.listed.ID, "serial-info")
		info.baud, info.serial = details.BaudRate, details.Serial
		if details.CanSetBaud && info.serial != nil && info.serial.Port == info.target {
			info.readBaud = info.readSharedBaud
			info.setBaud = info.changeSharedBaud
		}
	case "ssh":
		info.peerIP = s.sshPeerIP
		if info.peerIP == "" {
			info.lookupPeer = func(ctx context.Context) string {
				return localConnectionDetails(ctx, endpoint, s.listed.ID, "ssh-peer").PeerIP
			}
		}
	}
	return info
}

func localSerialBaud(ctx context.Context, endpoint, id string) int {
	return localConnectionDetails(ctx, endpoint, id, "serial-info").BaudRate
}

// A second attachment cannot infer live settings from a profile or a new
// DNS lookup. Older or remote Hosts simply omit unverified details.
func localConnectionDetails(ctx context.Context, endpoint, id, kind string) sshSetupMessage {
	host, err := localSSHHostEndpoint(endpoint)
	if err != nil || id == "" {
		return sshSetupMessage{}
	}
	timeout := 500 * time.Millisecond
	if kind == "ssh-info" {
		timeout = 3 * time.Second // Legacy viewers allow for the Host's two-second lookup.
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	reply, err := localHostRequest(ctx, host.Host, sshSetupMessage{Kind: kind, MCPPath: host.EscapedPath(), SessionID: id})
	if err != nil {
		return sshSetupMessage{}
	}
	return reply
}

func connectionTerminal(output io.Writer) *os.File {
	file, ok := output.(*os.File)
	if !ok || strings.EqualFold(os.Getenv("TERM"), "dumb") || !term.IsTerminal(int(file.Fd())) || !enableANSIOutput(file) {
		return nil
	}
	return file
}

// Only the SSH owner advertises a size to the peer. Every window manages
// its own local display, even when attached to an already open Session.
func sshContentRows(output io.Writer, cols, rows uint16) uint16 {
	if connectionTerminal(output) == nil {
		return rows
	}
	return highlight.ContentRows(cols, rows)
}

type connectionDisplay struct {
	*highlight.StatusLine
	terminal *os.File
	info     connectionInfo
}

// startConnectionDisplay installs the last stage after highlighting. Keep
// terminal detection on the original handle and join the watcher before
// restoring the user's console.
func startConnectionDisplay(ctx context.Context, output io.Writer, describe func() connectionInfo) (io.Writer, func() error, error) {
	noop := func() error { return nil }
	file := connectionTerminal(output)
	if file == nil {
		return output, noop, nil
	}
	size, err := terminalinput.ReadSize(file)
	if err != nil {
		return output, noop, nil
	}
	info := describe()
	if info.reference == "" || info.target == "" {
		return output, noop, nil
	}
	bar := highlight.NewStatusLine(file, info.fields())
	if err := bar.Resize(size.Columns, size.Rows); err != nil {
		return output, noop, errors.Join(err, bar.Close())
	}
	display := &connectionDisplay{bar, file, info}
	watchCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- terminalinput.WatchSize(watchCtx, file, size, bar.Resize)
	}()
	updated := make(chan error, 1)
	if info.lookupPeer != nil {
		go func() {
			info.peerIP = info.lookupPeer(watchCtx)
			if watchCtx.Err() != nil {
				updated <- nil
				return
			}
			updated <- bar.SetTarget(info.fields().Target)
		}()
	} else {
		updated <- nil
	}
	stop := func() error {
		cancel()
		return errors.Join(<-done, <-updated, bar.Close())
	}
	return display, stop, nil
}
