package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

var errSSHConnectionClosed = errors.New("authenticated SSH Session connection closed")

// sshFileGrant is immutable after publication. Entries carry no connection
// reference, so unused permissions cannot keep an SSH login alive.
type sshFileGrant map[config.SSHFilePermission]bool

func (g sshFileGrant) allows(owner transferOwner, request TransferRequest) bool {
	return g[config.SSHFilePermission{ClientID: owner.clientID, CredentialGeneration: owner.credential, Protocol: request.Transport, Direction: request.Direction}]
}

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
func (a *Application) resolveLiveSSHGrants(cfg config.FileTransfer) (map[string]sshFileGrant, error) {
	grants := make(map[string]sshFileGrant, len(cfg.LiveSessions))
	current := make(map[string]string)
	for _, owner := range a.sshConnections.snapshot() {
		current[owner.reference] = owner.id
	}
	for id, policy := range cfg.LiveSessions {
		if id == "" || current[policy.Reference] != id {
			return nil, errors.New("live file grant requires the current SSH Session ID and registration reference")
		}
		allowed, err := compileSSHFileGrant(policy.Allow)
		if err != nil {
			return nil, fmt.Errorf("SSH Session %q: %w", id, err)
		}
		grants[policy.Reference] = allowed
	}
	return grants, nil
}

type profileFileGrant struct {
	hostKey string
	allowed sshFileGrant
}

func compileProfileGrants(cfg config.FileTransfer) (map[string]profileFileGrant, error) {
	grants := make(map[string]profileFileGrant, len(cfg.ProfileGrants))
	for name, policy := range cfg.ProfileGrants {
		profile, ok := cfg.SSH[name]
		if !ok || name == "" || !policy.MatchesProfile(profile) {
			return nil, fmt.Errorf("SSH profile grant %q needs its configured account and a pinned SHA256 host key", name)
		}
		allowed, err := compileSSHFileGrant(policy.Allow)
		if err != nil {
			return nil, fmt.Errorf("SSH profile grant %q: %w", name, err)
		}
		grants[name] = profileFileGrant{hostKey: policy.HostKey, allowed: allowed}
	}
	return grants, nil
}

func compileSSHFileGrant(permissions []config.SSHFilePermission) (sshFileGrant, error) {
	if len(permissions) == 0 {
		return nil, errors.New("missing SSH file permissions")
	}
	allowed := make(sshFileGrant, len(permissions))
	for _, permission := range permissions {
		tag, err := hex.DecodeString(permission.CredentialGeneration)
		if err != nil || len(tag) != sha256.Size || permission.CredentialGeneration != hex.EncodeToString(tag) {
			return nil, errors.New("file grant requires a credential generation from clients grant-ref")
		}
		if permission.ClientID == "" || strings.TrimSpace(permission.ClientID) != permission.ClientID || permission.ClientID == "*" ||
			(permission.Protocol != "sftp" && permission.Protocol != "scp") || (permission.Direction != "send" && permission.Direction != "receive") {
			return nil, errors.New("file grant requires a client ID, sftp or scp protocol, and send or receive direction")
		}
		if allowed[permission] {
			return nil, errors.New("duplicate SSH file permission")
		}
		allowed[permission] = true
	}
	return allowed, nil
}
