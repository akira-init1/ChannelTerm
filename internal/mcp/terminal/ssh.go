package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// SSHOpenTool opens a shared shell with Host-selected credentials and trust.
// The local CLI separately owns interactive password and trust decisions.
type SSHOpenTool struct {
	Application *app.Application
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
		return nil, sshOpenError(cfg, err)
	}
	return tool.Result{"session_id": opened.Info.ID, "session_ref": opened.Info.Metadata.Reference, "reused": opened.Reused}, nil
}

// Restrict copyable commands to literal arguments that need no shell escaping.
var shellSafeSSHUser = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)
var shellSafeSSHHost = regexp.MustCompile(`^[a-zA-Z0-9_:][a-zA-Z0-9_.:-]*$`)

func sshOpenError(cfg sshtransport.Config, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var stage *sshtransport.StageError
	if !errors.As(err, &stage) {
		return err
	}
	var message string
	switch stage.Stage {
	case "host-key":
		message = "SSH server identity needs local verification; inspect the fingerprint before confirming"
		if sshtransport.ChangedHostKey(err) {
			message = "SSH host key changed; verify the old and new fingerprints in the local terminal"
		}
	case "authentication":
		message = "SSH authentication failed; check the account or log in with the board password"
	case "identity":
		switch {
		case errors.Is(err, sshtransport.ErrPassphraseRequired):
			message = "SSH private key needs a passphrase in a local terminal"
		case errors.Is(err, os.ErrNotExist):
			message = "The selected ChannelTerm SSH key file is missing"
		default:
			message = "No usable ChannelTerm SSH login identity; check the key binding or run channelterm setup key"
		}
	default:
		return err
	}
	if shellSafeSSHUser.MatchString(cfg.User) && shellSafeSSHHost.MatchString(cfg.Host) {
		return fmt.Errorf("%s. Open a shared shell locally: channelterm ssh %s@%s -p %d. Then retry to reuse it", message, cfg.User, cfg.Host, cfg.Port)
	}
	return fmt.Errorf("%s. Open the shared SSH shell in a local terminal, then retry", message)
}
