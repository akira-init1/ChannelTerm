package command

import (
	"bufio"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// sshSetupMessage is private to the authenticated local CLI connection. A
// single setup carries ordered challenges, followed by resize for its own
// newly created shell only. No secret is placed in a URL, log or MCP tool.
type sshSetupMessage struct {
	Kind                                      string
	View                                      *hostView             `json:",omitempty"`
	Token, User, Host, Label, Term, TrustPath string                `json:",omitempty"`
	Identities                                []string              `json:",omitempty"`
	Port, Columns, Rows, KeepAliveCount       int                   `json:",omitempty"`
	Timeout, KeepAliveInterval, WriteTimeout  time.Duration         `json:",omitempty"`
	Interactive                               bool                  `json:",omitempty"`
	Key                                       *sshtransport.HostKey `json:",omitempty"`
	MCPPath                                   string                `json:",omitempty"`
	ExpectedInstance                          string                `json:",omitempty"`
	Reference                                 string                `json:",omitempty"`
	Serial                                    *config.SerialProfile `json:",omitempty"`
	SessionID                                 string                `json:",omitempty"`
	PeerIP                                    string                `json:",omitempty"`
	Hostname                                  string                `json:",omitempty"`
	BaudRate                                  int                   `json:",omitempty"`
	ExpectedBaud                              int                   `json:",omitempty"`
	CanSetBaud                                bool                  `json:",omitempty"`
	Path                                      string                `json:",omitempty"`
	Secret                                    []byte                `json:",omitempty"`
	Approved                                  bool                  `json:",omitempty"`
	Result                                    *app.OpenSSHResult    `json:",omitempty"`
	Error                                     string                `json:",omitempty"`
}

type sshControl struct {
	net.Conn
	input  *bufio.Scanner
	output *json.Encoder
}

func newSSHControl(c net.Conn) *sshControl {
	scanner := bufio.NewScanner(c)
	// A reviewed Host snapshot can contain many Sessions. Keep a hard bound.
	scanner.Buffer(nil, 1<<20)
	return &sshControl{Conn: c, input: scanner, output: json.NewEncoder(c)}
}
func (c *sshControl) read() (sshSetupMessage, error) {
	var msg sshSetupMessage
	if !c.input.Scan() {
		if err := c.input.Err(); err != nil {
			return msg, err
		}
		return msg, net.ErrClosed
	}
	err := json.Unmarshal(c.input.Bytes(), &msg)
	clear(c.input.Bytes())
	return msg, err
}
func (c *sshControl) resize(cols, rows uint16) error {
	if err := c.output.Encode(sshSetupMessage{Kind: "resize", Columns: int(cols), Rows: int(rows)}); err != nil {
		return err
	}
	reply, err := c.read()
	if err != nil {
		return err
	}
	if reply.Kind != "resized" {
		return fmt.Errorf("resize shared SSH: %s", reply.Error)
	}
	return nil
}

// sharedSSHClient owns both connections until attach transfers the MCP client
// to the terminal. Only the control socket is interrupted by resize cancellation.
type sharedSSHClient struct {
	control *sshControl
	pending *mcpAttachSession
}

func (s *sharedSSHClient) attach(ctx context.Context, _ string, id string) (attachSession, error) {
	attached := s.pending
	s.pending = nil
	return attached.attach(ctx, id)
}

// Close releases local resources only. The Host owns the SSH Session.
func (s *sharedSSHClient) Close() error {
	err := s.control.Close()
	if s.pending != nil {
		err = errors.Join(err, s.pending.Close())
	}
	return err
}

func openSharedSSH(ctx context.Context, endpoint *url.URL, config sshtransport.Config, label string) (_ *sharedSSHClient, _ app.OpenSSHResult, err error) {
	var empty app.OpenSSHResult
	cfg, err := localSSHTLS()
	if err != nil {
		return nil, empty, err
	}
	if err := ensurePersistentHost(ctx, endpoint.String()); err != nil {
		return nil, empty, err
	}
	conn, err := dialOperator(ctx, endpoint.Host, cfg)
	if err != nil {
		return nil, empty, fmt.Errorf("cannot join shared SSH Host at %s: %w", endpoint, err)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	c := newSSHControl(conn)
	shared := &sharedSSHClient{control: c}
	defer func() {
		if err != nil {
			_ = shared.Close()
		}
	}()
	token, err := loadHTTPAuthToken()
	if err != nil {
		return nil, empty, err
	}
	// Older Hosts ignore MCPPath. Verify the HTTP route after authenticating
	// the local operator socket, before any request that could create a shell.
	// The Host waits up to five seconds for the initial control message.
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	remote, host, err := connectMCPClientWithToken(check, endpoint.String(), token)
	cancel()
	if err != nil {
		return nil, empty, fmt.Errorf("verify shared SSH Host: %w", err)
	}
	shared.pending = &mcpAttachSession{client: remote, host: host}
	req := sshSetupMessage{
		Kind: "open", MCPPath: endpoint.EscapedPath(), Token: token,
		User: config.User, Host: config.Host, Port: config.Port, Label: label,
		Term: config.Term, Columns: config.Columns, Rows: config.Rows, Timeout: config.Timeout,
		KeepAliveInterval: config.KeepAliveInterval, KeepAliveCount: config.KeepAliveCountMax,
		WriteTimeout: config.WriteTimeout, Interactive: config.Password != nil,
	}
	req.TrustPath, err = filepath.Abs(config.KnownHostsPath)
	if err != nil {
		return nil, empty, err
	}
	for _, path := range append([]string{config.PrivateKeyPath}, config.PrivateKeyPaths...) {
		if path == "" {
			continue
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, empty, err
		}
		req.Identities = append(req.Identities, absolute)
	}
	if err := ctx.Err(); err != nil {
		return nil, empty, err
	}
	if err := c.output.Encode(req); err != nil {
		return nil, empty, err
	}
	for {
		prompt, err := c.read()
		if err != nil {
			return nil, empty, err
		}
		reply := sshSetupMessage{Kind: "answer"}
		switch {
		case prompt.Kind == "opened" && prompt.Result != nil:
			shared.pending.sshPeerIP = prompt.PeerIP
			return shared, *prompt.Result, nil
		case prompt.Kind == "error":
			return nil, empty, errors.New(prompt.Error)
		case prompt.Kind == "password" && config.Password != nil:
			reply.Secret, err = config.Password(ctx)
		case prompt.Kind == "passphrase" && config.KeyPassphrase != nil:
			reply.Secret, err = config.KeyPassphrase(ctx, prompt.Path)
		case prompt.Kind == "trust" && prompt.Key != nil && config.ConfirmHostKey != nil:
			if prompt.Key.PreviousFingerprint != "" {
				reply.Approved, err = config.ConfirmChangedHostKey(ctx, *prompt.Key)
			} else {
				reply.Approved, err = config.ConfirmHostKey(ctx, *prompt.Key)
			}
		default:
			err = errors.New("unsupported local SSH setup challenge")
		}
		if err == nil {
			err = c.output.Encode(reply)
		}
		clear(reply.Secret)
		if err != nil {
			return nil, empty, err
		}
	}
}

func sshOperatorHandler(hostCtx context.Context, application *app.Application, cfg *tls.Config, token, mcpPath string, stopHost context.CancelFunc) http.HandlerFunc {
	return localOperatorHandler(hostCtx, application, cfg, token, mcpPath, stopHost, hostRecord{}, nil)
}

func localOperatorHandler(hostCtx context.Context, application *app.Application, cfg *tls.Config, token, mcpPath string, stopHost context.CancelFunc, record hostRecord, lifetime *hostLifetime) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Upgrade") != "channelterm-local-ssh" || !isLoopbackListen(r.RemoteAddr) {
			http.NotFound(w, r)
			return
		}
		raw, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer raw.Close()
		stop := context.AfterFunc(hostCtx, func() { raw.Close() })
		defer stop()
		raw.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: channelterm-local-ssh\r\n\r\n"); err != nil {
			return
		}
		if err = rw.Flush(); err != nil {
			return
		}
		conn := tls.Server(raw, cfg)
		if err = conn.HandshakeContext(hostCtx); err != nil {
			return
		}
		c := newSSHControl(conn)
		req, err := c.read()
		if err != nil || subtle.ConstantTimeCompare([]byte(req.Token), []byte(token)) != 1 {
			return
		}
		switch req.Kind {
		case "probe":
			_ = c.output.Encode(sshSetupMessage{Kind: "ok"})
			return
		case "host-terminal":
			if lifetime == nil || record.Instance == "" || !sameMCPPath(record.Path, req.MCPPath) {
				return
			}
			// Reject stale windows before registration can change idle policy.
			// Older clients do not send an expected instance.
			if req.ExpectedInstance != "" && req.ExpectedInstance != record.Instance {
				_ = c.output.Encode(sshSetupMessage{Kind: "error", Error: "Host instance changed"})
				return
			}
			release, ok := lifetime.terminal(req.SessionID)
			if !ok {
				_ = c.output.Encode(sshSetupMessage{Kind: "error", Error: "Session no longer available"})
				return
			}
			defer release()
			view := snapshotHost(record, application)
			view.Runtime = lifetime.info()
			if c.output.Encode(sshSetupMessage{Kind: "ok", View: &view}) != nil {
				return
			}
			raw.SetDeadline(time.Time{})
			// The socket has no further commands. EOF includes abrupt window exit.
			_, _ = c.read()
			return
		case "host-keep", "host-unkeep":
			if lifetime == nil || record.Instance == "" || req.View == nil || req.View.Record != record ||
				!sameMCPPath(record.Path, req.MCPPath) {
				_ = c.output.Encode(sshSetupMessage{Kind: "error", Error: "Host or Session changed; refresh and retry"})
				return
			}
			finish, ok := lifetime.beginKeepChange(req.SessionID, req.Kind == "host-keep")
			if !ok {
				_ = c.output.Encode(sshSetupMessage{Kind: "error", Error: "Host or Session changed; refresh and retry"})
				return
			}
			defer finish()
			_ = c.output.Encode(sshSetupMessage{Kind: "ok"})
			return
		case "host-info", "host-close", "host-stop":
			response := manageHostRequest(application, record, req)
			if response.View != nil && lifetime != nil {
				response.View.Runtime = lifetime.info()
			}
			_ = c.output.Encode(response)
			if req.Kind == "host-close" && response.Kind == "ok" && lifetime != nil {
				lifetime.notifyIdle()
			}
			// Once admission is sealed, finish shutdown even if the caller left.
			if req.Kind == "host-stop" && response.Kind == "ok" {
				stopHost()
			}
			return
		case "session-label":
			if req.MCPPath == "" || !sameMCPPath(req.MCPPath, mcpPath) {
				return
			}
			if err := application.SetSessionLabel(req.SessionID, req.Reference, req.Label); err != nil {
				_ = c.output.Encode(sshSetupMessage{Kind: "error", Error: err.Error()})
			} else {
				_ = c.output.Encode(sshSetupMessage{Kind: "ok"})
			}
			return
		case "serial-baud":
			if !req.Approved || req.MCPPath == "" || !sameMCPPath(req.MCPPath, mcpPath) {
				return
			}
			// Do not apply a queued change after the operator request times out.
			ctx, cancel := context.WithTimeout(hostCtx, 2*time.Second)
			defer cancel()
			profile, err := application.SetSerialBaudRate(ctx, req.SessionID, req.Reference, req.ExpectedBaud, req.BaudRate)
			if err != nil {
				_ = c.output.Encode(sshSetupMessage{Kind: "error", Error: err.Error()})
			} else {
				_ = c.output.Encode(sshSetupMessage{Kind: "ok", Serial: &profile})
			}
			return
		case "serial-info", "ssh-peer", "ssh-info":
			if req.MCPPath == "" || !sameMCPPath(req.MCPPath, mcpPath) {
				return
			}
			if req.Kind != "serial-info" {
				reply := sshSetupMessage{Kind: "ok", PeerIP: application.SSHPeerIP(req.SessionID)}
				// Only legacy viewers request a remote hostname lookup.
				if req.Kind == "ssh-info" {
					reply.Hostname = application.SSHHostname(hostCtx, req.SessionID)
				}
				_ = c.output.Encode(reply)
			} else if profile, ok := application.SerialSettings(req.SessionID); ok {
				_ = c.output.Encode(sshSetupMessage{Kind: "ok", BaudRate: profile.BaudRate, Serial: &profile, CanSetBaud: true})
			}
			return
		case "open":
			if req.MCPPath != "" && !sameMCPPath(req.MCPPath, mcpPath) {
				_ = c.output.Encode(sshSetupMessage{Kind: "error", Error: "selected MCP path does not match this Host"})
				return
			}
		default:
			return
		}
		raw.SetDeadline(time.Time{})
		serveSSHSetup(hostCtx, c, application, req, lifetime)
	}
}

// The reader cancels a pending handshake even when the CLI disappears while
// the Host is dialing or awaiting a trust decision. After success the Session
// belongs to the Manager and survives loss of this setup/resize connection.
func serveSSHSetup(parent context.Context, c *sshControl, application *app.Application, req sshSetupMessage, lifetime *hostLifetime) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	messages := make(chan sshSetupMessage)
	go func() {
		defer cancel()
		for {
			msg, err := c.read()
			if err != nil {
				return
			}
			select {
			case messages <- msg:
			case <-ctx.Done():
				return
			}
		}
	}()
	ask := func(promptCtx context.Context, msg sshSetupMessage) (sshSetupMessage, error) {
		if err := c.output.Encode(msg); err != nil {
			return sshSetupMessage{}, err
		}
		select {
		case <-ctx.Done():
			return sshSetupMessage{}, ctx.Err()
		case <-promptCtx.Done():
			return sshSetupMessage{}, promptCtx.Err()
		case answer := <-messages:
			if answer.Kind != "answer" {
				return sshSetupMessage{}, errors.New("unexpected SSH setup response")
			}
			return answer, nil
		}
	}
	config := sshtransport.Config{User: req.User, Host: req.Host, Port: req.Port, PrivateKeyPaths: req.Identities, KnownHostsPath: req.TrustPath, Timeout: req.Timeout, Term: req.Term, Columns: req.Columns, Rows: req.Rows, KeepAliveInterval: req.KeepAliveInterval, KeepAliveCountMax: req.KeepAliveCount, WriteTimeout: req.WriteTimeout}
	if req.Interactive {
		config.Password = func(promptCtx context.Context) ([]byte, error) {
			reply, err := ask(promptCtx, sshSetupMessage{Kind: "password"})
			return reply.Secret, err
		}
		config.KeyPassphrase = func(promptCtx context.Context, path string) ([]byte, error) {
			reply, err := ask(promptCtx, sshSetupMessage{Kind: "passphrase", Path: path})
			return reply.Secret, err
		}
		config.ConfirmHostKey = func(promptCtx context.Context, key sshtransport.HostKey) (bool, error) {
			reply, err := ask(promptCtx, sshSetupMessage{Kind: "trust", Key: &key})
			return reply.Approved, err
		}
		config.ConfirmChangedHostKey = config.ConfirmHostKey
	}
	if lifetime != nil && !lifetime.enter() {
		_ = c.output.Encode(sshSetupMessage{Kind: "error", Error: "Host is closing a Session"})
		return
	}
	opened, err := application.OpenSSH(ctx, app.OpenSSHRequest{Config: config, Label: req.Label, PrepareAuthentication: selectSSHIdentity})
	// Keep the control socket alive through the reply, including setup errors.
	// The resize loop below must not keep an otherwise idle Host running.
	if err != nil {
		_ = c.output.Encode(sshSetupMessage{Kind: "error", Error: err.Error()})
		if lifetime != nil {
			lifetime.leave()
		}
		return
	}
	if lifetime != nil {
		lifetime.opened(opened.Info.ID, terminalOpen, opened.Reused)
	}
	err = c.output.Encode(sshSetupMessage{Kind: "opened", Result: &opened, PeerIP: application.SSHPeerIP(opened.Info.ID)})
	if lifetime != nil {
		lifetime.leave()
	}
	if err != nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-messages:
			if msg.Kind != "resize" || opened.Reused || msg.Columns < 1 || msg.Rows < 1 || msg.Columns > 65535 || msg.Rows > 65535 {
				return
			}
			if err := application.ResizeSession(opened.Info.ID, uint16(msg.Columns), uint16(msg.Rows)); err != nil {
				_ = c.output.Encode(sshSetupMessage{Kind: "error", Error: err.Error()})
				return
			}
			if err := c.output.Encode(sshSetupMessage{Kind: "resized"}); err != nil {
				return
			}
		}
	}
}

func localHostRequest(ctx context.Context, address string, request sshSetupMessage) (sshSetupMessage, error) {
	reply, conn, err := openHostRequest(ctx, address, request)
	if conn != nil {
		_ = conn.Close()
	}
	return reply, err
}

// openHostRequest transfers the authenticated socket to its caller on success.
func openHostRequest(ctx context.Context, address string, request sshSetupMessage) (sshSetupMessage, net.Conn, error) {
	cfg, err := localSSHTLS()
	if err != nil {
		return sshSetupMessage{}, nil, err
	}
	conn, err := dialOperator(ctx, address, cfg)
	if err != nil {
		return sshSetupMessage{}, nil, err
	}
	owned := true
	defer func() {
		if owned {
			_ = conn.Close()
		}
	}()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	request.Token, err = loadHTTPAuthToken()
	if err != nil {
		return sshSetupMessage{}, nil, err
	}
	c := newSSHControl(conn)
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := c.output.Encode(request); err != nil {
		return sshSetupMessage{}, nil, err
	}
	response, err := c.read()
	if err != nil {
		return sshSetupMessage{}, nil, fmt.Errorf("local Host authentication or command failed: %w", err)
	}
	if response.Kind == "error" && response.Error != "" {
		return sshSetupMessage{}, nil, errors.New(response.Error)
	}
	if response.Kind != "ok" {
		return sshSetupMessage{}, nil, errors.New("unexpected local Host response")
	}
	owned = false
	return response, conn, nil
}
