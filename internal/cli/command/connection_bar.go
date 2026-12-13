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
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"golang.org/x/term"
)

type connectionInfo struct {
	reference, target, serialName string
	peerIP                        string
	hostname                      string
	lookup                        func(context.Context) (peerIP, hostname string)
	baud                          int
	private                       bool
}

func (info connectionInfo) label() string {
	if info.reference == "" || info.target == "" {
		return ""
	}
	target := info.target
	if ip := net.ParseIP(info.peerIP); ip != nil {
		user, address, ok := strings.Cut(target, "@")
		_, port, err := net.SplitHostPort(address)
		if ok && err == nil {
			target = user + "@" + net.JoinHostPort(ip.String(), port)
		}
	}
	if info.serialName != "" {
		target = info.serialName + " | " + target
	}
	text := info.reference + " | " + target
	if info.hostname != "" {
		text += " | " + info.hostname
	}
	if info.baud > 0 {
		text += " | " + strconv.Itoa(info.baud)
	}
	if info.private {
		text += " | private"
	}
	return text
}

func localSSHInfo(application *app.Application, id, reference, target string) connectionInfo {
	ip := application.SSHPeerIP(id)
	return connectionInfo{
		reference: reference, target: target, peerIP: ip,
		lookup: func(ctx context.Context) (string, string) {
			return ip, application.SSHHostname(ctx, id)
		},
	}
}

func (info connectionInfo) updatedLabel(ctx context.Context) string {
	ip, name := info.lookup(ctx)
	if ip != "" {
		info.peerIP = ip
	}
	info.hostname = name
	return info.label()
}

func (s *mcpAttachSession) connectionInfo(ctx context.Context, endpoint string) connectionInfo {
	info := connectionInfo{reference: s.listed.Reference, target: s.listed.Endpoint}
	switch s.listed.Transport {
	case "serial":
		info.serialName = s.listed.Label
		info.baud = localSerialBaud(ctx, endpoint, s.listed.ID)
	case "ssh":
		info.peerIP = s.sshPeerIP
		info.lookup = func(ctx context.Context) (string, string) {
			details := localConnectionDetails(ctx, endpoint, s.listed.ID, "ssh-info")
			return details.PeerIP, details.Hostname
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
		timeout = 3 * time.Second // includes the Host's two-second hostname lookup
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
	text := info.label()
	if text == "" {
		return output, noop, nil
	}
	bar := highlight.NewStatusLine(file, text)
	if err := bar.Resize(size.Columns, size.Rows); err != nil {
		return output, noop, errors.Join(err, bar.Close())
	}
	watchCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- terminalinput.WatchSize(watchCtx, file, size, bar.Resize)
	}()
	updated := make(chan error, 1)
	if info.lookup != nil {
		go func() {
			label := info.updatedLabel(watchCtx)
			if watchCtx.Err() != nil {
				updated <- nil
				return
			}
			updated <- bar.SetText(label)
		}()
	} else {
		updated <- nil
	}
	stop := func() error {
		cancel()
		return errors.Join(<-done, <-updated, bar.Close())
	}
	return &connectionDisplay{bar, file}, stop, nil
}
