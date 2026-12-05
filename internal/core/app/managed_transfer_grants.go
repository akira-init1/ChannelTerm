package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// fileGrant is immutable after publication. An unused permission holds no I/O resources.
type fileGrant map[config.FilePermission]bool

// fileServiceEnabledLocked is used by observers while holding the coordinator
// lock. A retained configuration rule alone does not make a disabled service available.
func (c *transferCoordinator) fileServiceEnabledLocked() bool {
	return !c.closed && filepath.IsAbs(c.settings.Root)
}

// permissionsFor returns only this issuance's independently granted operations.
// Keep protocol and direction paired so an SFTP upload cannot imply an SCP upload.
func (g fileGrant) permissionsFor(owner resultOwner) []string {
	var permissions []string
	for grant := range g {
		if grant.ClientID == owner.clientID && grant.CredentialGeneration == owner.credential {
			permissions = append(permissions, "file."+grant.Protocol+"."+grant.Direction)
		}
	}
	slices.Sort(permissions)
	return permissions
}

func (g fileGrant) allows(owner resultOwner, protocol, direction string) bool {
	return g[config.FilePermission{ClientID: owner.clientID, CredentialGeneration: owner.credential, Protocol: protocol, Direction: direction}]
}

// selectProtocol runs against the immutable grant used for task admission.
// Fix the authorized protocol before touching the device, including for retries.
func (g fileGrant) selectProtocol(owner resultOwner, backend string, request TransferRequest) (string, bool) {
	var candidates []string
	switch backend {
	case "serial":
		candidates = []string{"serial"}
	case "ssh":
		candidates = []string{"sftp", "scp"}
	default:
		return "", false
	}
	for _, protocol := range candidates {
		if request.Transport != "" && request.Transport != protocol {
			continue
		}
		if owner.local && protocol == "serial" || g.allows(owner, protocol, request.Direction) {
			return protocol, true
		}
	}
	return "", false
}

// resolveLiveFileGrants translates the registration observed by the operator
// into the runtime reference used by the transfer coordinator.
func (a *Application) resolveLiveFileGrants(cfg config.FileTransfer) (map[string]fileGrant, error) {
	grants := make(map[string]fileGrant, len(cfg.LiveSessions))
	if len(cfg.LiveSessions) == 0 {
		return grants, nil
	}
	type registration struct{ id, reference, backend string }
	current := make(map[string]registration)
	for _, info := range a.manager.ListInfo() {
		if info.State == session.StateOpen && info.Metadata.Transport == "serial" {
			current[info.Generation] = registration{info.ID, info.Metadata.Reference, "serial"}
		}
	}
	// A file task can survive PTY closure. The physical SSH owner retains the
	// original registration until all independently admitted uses have ended.
	for _, owner := range a.sshConnections.snapshot() {
		current[owner.generation] = registration{owner.id, owner.reference, "ssh"}
	}
	for id, policy := range cfg.LiveSessions {
		target, ok := current[policy.RegistrationGeneration]
		if !ok || id == "" || target.id != id || policy.RegistrationGeneration == "" {
			return nil, errors.New("live file grant requires the Session ID and registration_generation from the same Host session list entry")
		}
		allowed, err := compileFileGrant(target.backend, policy.Allow)
		if err != nil {
			return nil, fmt.Errorf("Session %q: %w", id, err)
		}
		grants[target.reference] = allowed
	}
	return grants, nil
}

type profileFileGrant struct {
	hostKey string
	allowed fileGrant
}

// Check the durable rules against one catalog snapshot before taking the
// admission lock. Unbound resources may belong to other local Hosts.
func (a *Application) compileChannelFileGrants(policies map[string]config.ChannelFilePolicy) (map[string]fileGrant, error) {
	if len(policies) == 0 {
		return nil, nil
	}
	if a.catalog.Path == "" {
		return nil, errors.New("Channel file permissions require a saved Channel catalog")
	}
	channels, err := a.catalog.List()
	if err != nil {
		return nil, fmt.Errorf("read saved Channels: %w", err)
	}
	grants := make(map[string]fileGrant, len(policies))
	for _, channel := range channels {
		policy, ok := policies[channel.ID]
		if !ok {
			continue
		}
		if !policy.MatchesTarget(channel) {
			return nil, fmt.Errorf("Channel %q file permissions require its exact saved target", channel.ID)
		}
		allowed, err := compileFileGrant(channel.Backend, policy.Allow)
		if err != nil {
			return nil, fmt.Errorf("Channel %q: %w", channel.ID, err)
		}
		grants[channel.ID] = allowed
	}
	if len(grants) != len(policies) {
		return nil, errors.New("unknown Channel ID in file_transfer.channel_grants")
	}
	return grants, nil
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
