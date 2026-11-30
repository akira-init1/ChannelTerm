package app

import (
	"errors"
	"fmt"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

var errSSHConnectionClosed = errors.New("authenticated SSH Session connection closed")

// fileCapableSSHSession retains the connection-specific file opener belonging
// to this registration. The Core remains the sole owner of the terminal.
type fileCapableSSHSession struct {
	*session.Core
	source *sshtransport.ShellTransport
}

// liveSSHGrant contains credential IDs, never SSH credentials or a reference
// that would retain the terminal after it closes.
type liveSSHGrant map[string]bool

// resolveLiveSSHGrants binds explicit human grants to never-reused Manager
// references. A subsequent Session at the same endpoint needs a fresh grant.
func (a *Application) resolveLiveSSHGrants(cfg config.FileTransfer) (map[string]liveSSHGrant, error) {
	grants := make(map[string]liveSSHGrant, len(cfg.LiveSessions))
	for id, clients := range cfg.LiveSessions {
		t, ref, ok := a.manager.GetWithReference(id)
		live, capable := t.(*fileCapableSSHSession)
		if !ok || !capable || id != t.ID() || t.State() != session.StateOpen {
			return nil, fmt.Errorf("live file grant requires an open Host-owned SSH Session with exact opaque ID %q", id)
		}
		select {
		case <-live.source.ConnectionDone():
			return nil, errSSHConnectionClosed
		default:
		}
		allowed := make(map[string]bool, len(clients))
		for _, client := range clients {
			if client == "" || strings.TrimSpace(client) != client || client == "*" || allowed[client] {
				return nil, fmt.Errorf("invalid or duplicate client ID for live SSH Session %q", id)
			}
			allowed[client] = true
		}
		if len(allowed) == 0 {
			return nil, fmt.Errorf("no authorized client IDs for live SSH Session %q", id)
		}
		grants[ref] = allowed
	}
	return grants, nil
}
