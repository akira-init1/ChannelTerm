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

// liveSSHGrant contains credential IDs, never SSH credentials or a reference
// that would retain the terminal after it closes.
type liveSSHGrant map[string]bool

// closeDisconnectedRegistration preserves explicit disconnect semantics. The
// physical owner fences admissions and wakes every use of this registration.
// A terminal that exits normally releases just its PTY through Core.Close.
func (a *Application) closeDisconnectedRegistration(t session.Session, ref, reason string) error {
	var err error
	if connection := a.sshConnections.connection(ref); connection != nil {
		err = a.disconnectSSH(connection, ref)
	}
	return errors.Join(err, a.manager.CloseRemoved(t, ref, reason))
}

func (a *Application) disconnectSSH(c *sshtransport.Connection, ref string) error {
	err := c.Disconnect()
	a.transfers.mu.Lock()
	var workers []*transferRun
	for _, run := range a.transfers.runs {
		if run.request.SessionID == ref {
			run.cancel()
			workers = append(workers, run)
		}
	}
	a.transfers.mu.Unlock()
	for _, run := range workers {
		<-run.done
	}
	return err
}

// resolveLiveSSHGrants binds explicit human grants to never-reused Manager
// references. A subsequent Session at the same endpoint needs a fresh grant.
func (a *Application) resolveLiveSSHGrants(cfg config.FileTransfer) (map[string]liveSSHGrant, error) {
	grants := make(map[string]liveSSHGrant, len(cfg.LiveSessions))
	owners := a.sshConnections.snapshot()
	for id, clients := range cfg.LiveSessions {
		var ref string
		for _, owner := range owners {
			if owner.id == id {
				if ref != "" {
					return nil, errors.New("ambiguous SSH connection identity")
				}
				ref = owner.reference
			}
		}
		if ref == "" {
			return nil, fmt.Errorf("live file grant requires a Host-owned SSH connection with exact opaque Session ID %q", id)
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
