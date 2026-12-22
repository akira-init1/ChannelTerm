package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// SSHOpenTool opens a shared shell with Host-selected credentials and trust.
// The local CLI separately owns interactive password and trust decisions.
type SSHOpenTool struct {
	Application *app.Application
	// HostEndpoint is the actual local MCP listener URL used for operator handoff.
	HostEndpoint string
	// Configure selects local identity and known_hosts paths; no caller-selected
	// files or secret values are accepted through MCP.
	Configure func(*sshtransport.Config) error
}

// Name returns the published tool identifier.
func (*SSHOpenTool) Name() string { return "terminal_open_ssh" }

// Description describes prerequisites and the interactive fallback.
func (*SSHOpenTool) Description() string {
	return "Open or reuse a shared SSH shell with a Host-local private key and verified host key. For password login or host trust confirmation, use channelterm ssh in a local terminal."
}

// InputSchema intentionally exposes only the destination and display label.
func (*SSHOpenTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Required: []string{"user", "host"}, Properties: map[string]tool.InputProperty{
		"user": {Type: "string", Description: "SSH login user."}, "host": {Type: "string", Description: "Hostname or unbracketed IP address."}, "port": {Type: "integer", Description: "SSH server port, default 22."}, "label": {Type: "string", Description: "Optional Session label."},
	}}
}

// Call opens through Application and returns the same references used by attach.
func (t *SSHOpenTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var args struct {
		User, Host, Label string
		Port              *int
	}
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	if err := validateSessionLabel(args.Label); err != nil {
		return nil, err
	}
	cfg := sshtransport.Config{User: args.User, Host: args.Host, Port: 22}
	if args.Port != nil {
		cfg.Port = *args.Port
	}
	if cfg.Port < 1 || cfg.Port > 65535 || cfg.User == "" || cfg.Host == "" {
		return nil, errors.New("SSH requires a user, host and port between 1 and 65535")
	}
	opened, err := t.Application.OpenSSH(ctx, app.OpenSSHRequest{Config: cfg, Label: args.Label, PrepareAuthentication: t.Configure})
	if err != nil {
		return nil, sshOpenError(cfg, t.HostEndpoint, err)
	}
	return tool.Result{"session_id": opened.Info.ID, "session_ref": opened.Info.Metadata.Reference, "reused": opened.Reused}, nil
}

// Restrict copyable commands to literal arguments that need no shell escaping.
var shellSafeSSHUser = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)
var shellSafeMCPPath = regexp.MustCompile(`^/[a-zA-Z0-9/_.~-]*$`)
var shellSafeSSHHost = regexp.MustCompile(`^[a-zA-Z0-9_:][a-zA-Z0-9_.:-]*$`)

// sshActionError exposes a stable MCP code while preserving the original cause.
type sshActionError struct {
	code, message string
	cause         error
}

func (e *sshActionError) Error() string     { return e.message }
func (e *sshActionError) ErrorCode() string { return e.code }
func (e *sshActionError) Unwrap() error     { return e.cause }

func sshOpenError(cfg sshtransport.Config, hostEndpoint string, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	address := net.JoinHostPort(cfg.Host, fmt.Sprint(cfg.Port))
	var network net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout() {
		return &sshActionError{"timeout", fmt.Sprintf("SSH setup timed out for %q; check reachability and the SSH port", address), err}
	}
	var stage *sshtransport.StageError
	if !errors.As(err, &stage) {
		return err
	}
	failure := &sshActionError{cause: err}
	var missing *config.MissingSSHIdentity
	switch stage.Stage {
	case "dns", "connect":
		failure.code = "ssh_" + stage.Stage + "_failed"
		failure.message = fmt.Sprintf("SSH %s failed for %q: %v", stage.Stage, address, stage.Err)
		return failure
	case "host-key":
		switch {
		case sshtransport.ChangedHostKey(err):
			failure.code = "ssh_host_key_changed"
			failure.message = "SSH host key changed; verify the old and new fingerprints in the local terminal"
		case sshtransport.UnknownHostKey(err) || errors.Is(err, os.ErrNotExist):
			failure.code = "ssh_host_key_unknown"
			failure.message = "SSH server identity needs local verification; inspect the fingerprint before confirming"
		default:
			failure.code = "ssh_host_key_invalid"
			failure.message = "SSH host trust verification failed; inspect the Host trust records before reconnecting"
			return failure
		}
	case "authentication":
		failure.code = "ssh_authentication_failed"
		failure.message = "SSH authentication failed; check the account or log in with the board password"
	case "identity":
		switch {
		case errors.As(err, &missing):
			failure.code = "ssh_identity_missing"
			failure.message = fmt.Sprintf("SSH identity %q bound to %q is missing; restore the key or correct the binding", missing.Name, cfg.User+"@"+address)
			return failure
		case errors.Is(err, sshtransport.ErrPassphraseRequired):
			failure.code = "ssh_passphrase_required"
			failure.message = "SSH private key needs a passphrase in a local terminal"
		case errors.Is(err, sshtransport.ErrNoLoginIdentity):
			failure.code = "ssh_login_required"
			failure.message = "No default SSH login key; use local password login or set up a ChannelTerm identity"
		default:
			failure.code = "ssh_identity_invalid"
			failure.message = "The selected SSH identity is unusable; inspect the Host key configuration"
			return failure
		}
	default:
		return err
	}
	command := localSSHCommand(cfg, hostEndpoint)
	if command != "" {
		failure.message += ". Open a shared shell locally: " + command + ". Then retry to reuse it"
	} else {
		failure.message += ". Open the shared shell on the same Host in a local terminal, then retry"
	}
	return failure
}

func localSSHCommand(cfg sshtransport.Config, endpoint string) string {
	if !shellSafeSSHUser.MatchString(cfg.User) || !shellSafeSSHHost.MatchString(cfg.Host) {
		return ""
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(endpoint, "#") || u.RawPath != "" || !shellSafeMCPPath.MatchString(u.EscapedPath()) {
		return ""
	}
	if port, err := strconv.ParseUint(u.Port(), 10, 16); err != nil || port == 0 {
		return ""
	}
	// Even 37099 must be explicit: the operator's configured Host may differ.
	cmd := fmt.Sprintf("channelterm ssh %s@%s -p %d", cfg.User, cfg.Host, cfg.Port)
	if u.Hostname() == "127.0.0.1" && u.Path == "/mcp" {
		return cmd + " --endpoint " + u.Port()
	}
	// Quoted loopback URLs cover custom paths and IPv6 on POSIX and PowerShell.
	return cmd + " --endpoint '" + endpoint + "'"
}
