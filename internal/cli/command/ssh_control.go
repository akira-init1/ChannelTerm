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
	"path/filepath"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// sshSetupMessage is private to the authenticated local CLI connection. A
// single setup carries ordered challenges, followed by resize for its own
// newly created shell only. No secret is placed in a URL, log or MCP tool.
type sshSetupMessage struct {
	Kind                                      string
	Token, User, Host, Label, Term, TrustPath string                `json:",omitempty"`
	Identities                                []string              `json:",omitempty"`
	Port, Columns, Rows, KeepAliveCount       int                   `json:",omitempty"`
	Timeout, KeepAliveInterval, WriteTimeout  time.Duration         `json:",omitempty"`
	Interactive                               bool                  `json:",omitempty"`
	Key                                       *sshtransport.HostKey `json:",omitempty"`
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
	return &sshControl{Conn: c, input: bufio.NewScanner(c), output: json.NewEncoder(c)}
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

func openSharedSSH(ctx context.Context, address string, config sshtransport.Config, label string) (*sshControl, app.OpenSSHResult, error) {
	var empty app.OpenSSHResult
	cfg, err := localSSHTLS()
	if err != nil {
		return nil, empty, err
	}
	if err := ensurePersistentHost(ctx, httpEndpoint(address, defaultMCPPath)); err != nil {
		return nil, empty, err
	}
	conn, err := dialOperator(ctx, address, cfg)
	if err != nil {
		return nil, empty, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	c := newSSHControl(conn)
	token, err := loadHTTPAuthToken()
	if err != nil {
		conn.Close()
		return nil, empty, err
	}
	req := sshSetupMessage{Kind: "open", Token: token, User: config.User, Host: config.Host, Port: config.Port, Label: label, Term: config.Term, Columns: config.Columns, Rows: config.Rows, Timeout: config.Timeout, KeepAliveInterval: config.KeepAliveInterval, KeepAliveCount: config.KeepAliveCountMax, WriteTimeout: config.WriteTimeout, Interactive: config.Password != nil}
	req.TrustPath, err = filepath.Abs(config.KnownHostsPath)
	if err != nil {
		conn.Close()
		return nil, empty, err
	}
	for _, path := range append([]string{config.PrivateKeyPath}, config.PrivateKeyPaths...) {
		if path == "" {
			continue
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			conn.Close()
			return nil, empty, err
		}
		req.Identities = append(req.Identities, absolute)
	}
	if err := c.output.Encode(req); err != nil {
		conn.Close()
		return nil, empty, err
	}
	for {
		prompt, err := c.read()
		if err != nil {
			conn.Close()
			return nil, empty, err
		}
		reply := sshSetupMessage{Kind: "answer"}
		switch {
		case prompt.Kind == "opened" && prompt.Result != nil:
			return c, *prompt.Result, nil
		case prompt.Kind == "error":
			conn.Close()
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
			conn.Close()
			return nil, empty, err
		}
	}
}

func sshOperatorHandler(hostCtx context.Context, application *app.Application, cfg *tls.Config, token string, stopHost context.CancelFunc) http.HandlerFunc {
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
		case "probe", "stop":
			if err := c.output.Encode(sshSetupMessage{Kind: "ok"}); err == nil && req.Kind == "stop" {
				stopHost()
			}
			return
		case "open":
		default:
			return
		}
		raw.SetDeadline(time.Time{})
		serveSSHSetup(hostCtx, c, application, req)
	}
}

// The reader cancels a pending handshake even when the CLI disappears while
// the Host is dialing or awaiting a trust decision. After success the Session
// belongs to the Manager and survives loss of this setup/resize connection.
func serveSSHSetup(parent context.Context, c *sshControl, application *app.Application, req sshSetupMessage) {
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
	opened, err := application.OpenSSH(ctx, app.OpenSSHRequest{Config: config, Label: req.Label, PrepareAuthentication: selectSSHIdentity})
	if err != nil {
		_ = c.output.Encode(sshSetupMessage{Kind: "error", Error: err.Error()})
		return
	}
	if err := c.output.Encode(sshSetupMessage{Kind: "opened", Result: &opened}); err != nil {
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

// localHostCommand authenticates a listener before releasing the MCP bearer or
// requesting a shutdown. It never starts a Host as a side effect.
func localHostCommand(ctx context.Context, kind string) error {
	cfg, err := localSSHTLS()
	if err != nil {
		return err
	}
	conn, err := dialOperator(ctx, defaultMCPListen, cfg)
	if err != nil {
		return err
	}
	defer conn.Close()
	token, err := loadHTTPAuthToken()
	if err != nil {
		return err
	}
	c := newSSHControl(conn)
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := c.output.Encode(sshSetupMessage{Kind: kind, Token: token}); err != nil {
		return err
	}
	response, err := c.read()
	if err != nil {
		return fmt.Errorf("local Host authentication or command failed: %w", err)
	}
	if response.Kind != "ok" {
		return errors.New("unexpected local Host response")
	}
	return nil
}
