package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// fileGrant is immutable after publication. An unused permission holds no I/O resources.
type fileGrant map[config.FilePermission]bool

func (g fileGrant) allows(owner transferOwner, request TransferRequest) bool {
	return g[config.FilePermission{ClientID: owner.clientID, CredentialGeneration: owner.credential, Protocol: request.Transport, Direction: request.Direction}]
}

// resolveLiveFileGrants binds explicit human grants to never-reused Manager
// references. A subsequent Session at the same endpoint needs a fresh grant.
func (a *Application) resolveLiveFileGrants(cfg config.FileTransfer) (map[string]fileGrant, error) {
	grants := make(map[string]fileGrant, len(cfg.LiveSessions))
	// An SSH task can survive PTY closure. Its physical owner still identifies
	// the login that a reload can retain or revoke.
	current := make(map[string]string)
	for _, owner := range a.sshConnections.snapshot() {
		current[owner.reference] = owner.id
	}
	for id, policy := range cfg.LiveSessions {
		backend := "ssh"
		if id == "" || current[policy.Reference] != id {
			t, metadata, _ := a.manager.LookupRegistration(policy.Reference)
			if t == nil || t.ID() != id || metadata.Reference != policy.Reference || metadata.Transport != "serial" || t.State() != session.StateOpen {
				return nil, errors.New("live file grant requires the current Session ID and registration reference")
			}
			backend = "serial"
		}
		allowed, err := compileFileGrant(backend, policy.Allow)
		if err != nil {
			return nil, fmt.Errorf("Session %q: %w", id, err)
		}
		grants[policy.Reference] = allowed
	}
	return grants, nil
}

type profileFileGrant struct {
	hostKey string
	allowed fileGrant
}

func compileProfileGrants(cfg config.FileTransfer) (map[string]profileFileGrant, error) {
	grants := make(map[string]profileFileGrant, len(cfg.ProfileGrants))
	for name, policy := range cfg.ProfileGrants {
		profile, ok := cfg.SSH[name]
		if !ok || name == "" || !policy.MatchesProfile(profile) {
			return nil, fmt.Errorf("SSH profile grant %q needs its configured account and a pinned SHA256 host key", name)
		}
		allowed, err := compileFileGrant("ssh", policy.Allow)
		if err != nil {
			return nil, fmt.Errorf("SSH profile grant %q: %w", name, err)
		}
		grants[name] = profileFileGrant{hostKey: policy.HostKey, allowed: allowed}
	}
	return grants, nil
}

func compileFileGrant(backend string, permissions []config.FilePermission) (fileGrant, error) {
	if len(permissions) == 0 {
		return nil, errors.New("missing file permissions")
	}
	allowed := make(fileGrant, len(permissions))
	for _, permission := range permissions {
		tag, err := hex.DecodeString(permission.CredentialGeneration)
		if err != nil || len(tag) != sha256.Size || permission.CredentialGeneration != hex.EncodeToString(tag) {
			return nil, errors.New("file grant requires a credential generation from clients grant-ref")
		}
		supported := backend == "serial" && permission.Protocol == "serial" ||
			backend == "ssh" && (permission.Protocol == "sftp" || permission.Protocol == "scp")
		if permission.ClientID == "" || strings.TrimSpace(permission.ClientID) != permission.ClientID || permission.ClientID == "*" ||
			!supported || (permission.Direction != "send" && permission.Direction != "receive") {
			return nil, errors.New("file grant requires a client ID, a protocol supported by the target, and send or receive direction")
		}
		if allowed[permission] {
			return nil, errors.New("duplicate file permission")
		}
		allowed[permission] = true
	}
	return allowed, nil
}
