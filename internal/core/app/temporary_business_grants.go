package app

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// ProfileGrantTarget pins a dedicated file profile to the reviewed account,
// address, port and server key. The Host still verifies its trust database.
type ProfileGrantTarget struct {
	User    string `json:"user"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	HostKey string `json:"host_key"`
}

// The caller serializes file imports and verifies the Agent's active issuance.
// Temporary records for these resources have no durable execution authority.
func (a *Application) manageTemporaryResource(ctx context.Context, q BusinessGrantRequest, view BusinessGrantView, writeAllowed bool) (BusinessGrantView, error) {
	view.Temporary, view.Persistent, view.Effective, view.StoppingTransfers = []string{}, []string{}, []string{}, []string{}
	var err error
	c := &a.transfers
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return view, ErrHostDraining
	}
	if c.fileServiceEnabledLocked() {
		view.Root = c.settings.Root
	}
	var ref string
	var key config.ManualConnection
	var file fileGrant
	var rule config.TerminalAccessRule
	var lifetime context.Context
	open := true
	// Control status takes the Lease lock before the access lock.
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	if q.SSHProfile != "" {
		profile, ok := c.settings.SSH[q.SSHProfile]
		if !ok {
			return view, errors.New("unknown Host file profile")
		}
		profile = effectiveFileProfile(profile)
		grant := c.profiles[q.SSHProfile]
		target := ProfileGrantTarget{profile.User, profile.Host, profile.Port, grant.hostKey}
		view.ProfileTarget, view.SSHProfile = &target, q.SSHProfile
		view.Supported = []string{"file.scp.send", "file.scp.receive", "file.sftp.send", "file.sftp.receive"}
		key = connectionKey("ssh", profile.User+"@"+net.JoinHostPort(profile.Host, strconv.Itoa(profile.Port)))
		file = grant.allowed
		if q.Registration != "" {
			return view, errors.New("dedicated file profile has no Session registration")
		}
		if q.Action == "grant" {
			pin := q.ProfileTarget
			if pin == nil || pin.Host != profile.Host || pin.Port != profile.Port || pin.User != profile.User ||
				!(config.ProfileFilePolicy{User: pin.User, HostKey: pin.HostKey}).MatchesProfile(profile) ||
				len(file) > 0 && pin.HostKey != grant.hostKey {
				return view, errors.New("grant requires the reviewed profile account, address, port and trusted SSH fingerprint")
			}
			target.HostKey = pin.HostKey
		}
	} else {
		if q.ProfileTarget != nil || q.Registration == "" {
			return view, errors.New("Session access requires its exact registration generation")
		}
		ref, lifetime = a.manager.TemporaryRegistration(q.SessionID, q.Registration)
		if lifetime != nil {
			key = a.connectionFor(ref)
		} else {
			// A file worker may still own the SSH connection after its PTY
			// closes. It can be inspected or revoked, never granted new work.
			if q.Action == "grant" || q.Operation == ReviewedTerminalOperation {
				return view, ErrChannelNotOwned
			}
			for _, owner := range a.sshConnections.snapshot() {
				if owner.id == q.SessionID && owner.generation == q.Registration {
					ref = owner.reference
					key = connectionKey("ssh", owner.endpoint)
					break
				}
			}
			open = false
		}
		if ref == "" {
			return view, ErrChannelNotOwned
		}
		for _, b := range a.access.bindings {
			if b.reference == ref {
				return view, errors.New("use the saved Channel ID for this binding")
			}
		}
		view.SessionID, view.Registration, view.SessionEndpoint = q.SessionID, q.Registration, key.Endpoint
		view.Supported = channelOperations(key.Transport)
		rule = a.access.terminalPolicies[ref].rule
		file = c.manualLive[ref]
	}
	if err := q.validateEdit(view); err != nil {
		return view, err
	}
	if err := ctx.Err(); err != nil {
		return view, err
	}
	q.Generation = view.Generation
	if q.Action != "inspect" {
		rule, file, err = q.editTemporary(view.Supported, rule, file)
		if err != nil {
			return view, err
		}
		if q.SSHProfile != "" {
			if len(file) == 0 {
				delete(c.profiles, q.SSHProfile)
				view.ProfileTarget.HostKey = ""
			} else {
				if c.profiles == nil {
					c.profiles = make(map[string]profileFileGrant)
				}
				c.profiles[q.SSHProfile] = profileFileGrant{hostKey: view.ProfileTarget.HostKey, allowed: file}
			}
		} else {
			if lifetime != nil {
				if lifetime.Err() != nil {
					return view, ErrChannelNotOwned
				}
				before := a.access.terminalPolicies[ref]
				a.access.publishTemporaryPolicyLocked(ref, rule, lifetime)
				view.FencedTerminal = before.revokedOperations(q.AgentID, q.Generation)
			}
			c.setTemporaryFileGrantLocked(ref, file)
			c.replaceLiveGrantLocked(ref, file)
		}
		c.cancelRevokedLocked(c.settings, ref)
	}
	// These records grant only admission. Hardware ownership and Control
	// remain live constraints checked again when actual work begins.
	canAccess := open && !a.access.blocked[key]
	if a.access.channelAdmissionLocked(ctx, a.access.callChannelLocked(ctx, ref), key) != nil {
		canAccess = false
		view.BlockedBy = "channel_valve_closed"
	}
	fileEnabled := canAccess && c.fileServiceEnabledLocked() && writeAllowed && (key.Transport == "ssh" || !a.sessionPausedLocked(ref))
	for _, op := range view.Supported {
		if m := terminalRuleOperation(&rule, op); m != nil {
			if (*m)[q.AgentID] != q.Generation {
				continue
			}
			if canAccess && (op == "terminal.read" || writeAllowed) && a.access.terminalPolicies[ref].grant(q.AgentID, q.Generation, terminalEffect(strings.TrimPrefix(op, "terminal."))) != nil {
				view.Effective = append(view.Effective, op)
			}
		} else {
			if !file[q.filePermission(op)] {
				continue
			}
			if fileEnabled {
				view.Effective = append(view.Effective, op)
			}
		}
		view.Temporary = append(view.Temporary, op)
	}
	view.StoppingTransfers = c.stoppingTransfersLocked(q.AgentID, q.Generation, ref, q.SSHProfile)
	return view, nil
}
