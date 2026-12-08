package config

import (
	"context"
	"errors"
	"path/filepath"
)

// SSHBusinessPolicy is an administrator's complete business delegation for one
// Agent issuance and designated executor. A nil Grant withdraws this authority.
type SSHBusinessPolicy struct {
	ExecutorID string            `json:"executor_id"`
	ChannelID  string            `json:"channel_id"`
	AgentID    string            `json:"agent_id"`
	Generation string            `json:"credential_generation"`
	Grant      *SSHBusinessGrant `json:"grant"`
}

// SSHBusinessGrant pins independently approved operations to an SSH account,
// peer and port. Each file direction is limited to the stated Host root.
type SSHBusinessGrant struct {
	Endpoint    string `json:"endpoint"`
	Port        int    `json:"port"`
	HostKey     string `json:"host_key"`
	Read        bool   `json:"terminal_read,omitempty"`
	Write       bool   `json:"terminal_write,omitempty"`
	Exec        bool   `json:"terminal_exec,omitempty"`
	Root        string `json:"root,omitempty"`
	SFTPSend    bool   `json:"sftp_send,omitempty"`
	SFTPReceive bool   `json:"sftp_receive,omitempty"`
	SCPSend     bool   `json:"scp_send,omitempty"`
	SCPReceive  bool   `json:"scp_receive,omitempty"`
}

// Matches checks the reviewed peer against the verified registration.
func (g SSHBusinessGrant) Matches(c SavedChannel) bool {
	target := ChannelTarget{Endpoint: g.Endpoint, SSHPort: g.Port, SSHHostKey: g.HostKey}
	return c.Backend == "ssh" && target.MatchesTarget(c)
}

// Validate checks the management subject, pinned SSH target and operation bounds.
func (p SSHBusinessPolicy) Validate() error {
	if p.ExecutorID == "" || !ValidChannelID(p.ChannelID) || !ValidClientID(p.AgentID) || !ValidCredentialGeneration(p.Generation) {
		return errors.New("invalid SSH business delegation subject")
	}
	g := p.Grant
	if g == nil {
		return nil
	}
	c := SavedChannel{ID: p.ChannelID, Name: p.ChannelID, Backend: "ssh", Endpoint: g.Endpoint, SSHPort: g.Port, SSHHostKey: g.HostKey}
	if c.validate() != nil || g.HostKey == "" {
		return errors.New("business delegation requires a pinned SSH account")
	}
	files := g.SFTPSend || g.SFTPReceive || g.SCPSend || g.SCPReceive
	if files && (!filepath.IsAbs(g.Root) || filepath.Clean(g.Root) != g.Root) || !files && g.Root != "" {
		return errors.New("file operations require a clean absolute Host root")
	}
	if !files && !g.Read && !g.Write && !g.Exec {
		return errors.New("select at least one operation or withdraw the grant")
	}
	return nil
}

// SetBusinessDelegation replaces one policy under the credential registry lock.
// Retirement deletes both login and business authority for the exact issuance.
func (s ClientStore) SetBusinessDelegation(ctx context.Context, p SSHBusinessPolicy) error {
	return s.SetBusinessOperation(ctx, p, "all")
}

// SetBusinessOperation publishes the operator's updated policy. A direct edit
// to read takes ownership of that bit from a previous approval. Edits to
// unrelated effects preserve the receipt's ability to withdraw its own read.
func (s ClientStore) SetBusinessOperation(ctx context.Context, p SSHBusinessPolicy, operation string) error {
	if err := p.Validate(); err != nil {
		return err
	}
	return s.updateLoginAuthority(ctx, p.AgentID, p.Generation, func(file *SSHLoginAuthority) bool {
		changed := false
		for _, r := range file.ReadRequests {
			if r.Target.ID != p.ChannelID {
				continue
			}
			if r.State == "pending" {
				r.Record("stale", "business_policy_changed", "host")
				changed = true
			} else if r.State == "approved" && (operation == "all" || operation == "terminal.read") {
				r.Record("superseded", "business_policy_replaced", "host")
				changed = true
			}
		}
		if p.Grant == nil {
			_, existed := file.Business[p.ChannelID]
			delete(file.Business, p.ChannelID)
			return existed || changed
		}
		if file.Business == nil {
			file.Business = make(map[string]SSHBusinessPolicy)
		}
		file.Business[p.ChannelID] = p
		return true
	})
}
