package terminal

import (
	"context"
	"encoding/json"
	"errors"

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
	if err := t.Configure(&cfg); err != nil {
		return nil, err
	}
	opened, err := t.Application.OpenSSH(ctx, app.OpenSSHRequest{Config: cfg, Label: args.Label})
	if err != nil {
		return nil, err
	}
	return tool.Result{"session_id": opened.Info.ID, "session_ref": opened.Info.Metadata.Reference, "reused": opened.Reused}, nil
}
