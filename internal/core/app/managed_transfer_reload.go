package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// ReloadFileTransferConfig replaces only the managed transfer grant from the
// Host's startup path. Only authenticated human management requests qualify.
// Publication fences new admissions and requests cancellation of affected workers.
// Their status remains observable while cleanup proceeds independently.
func (a *Application) ReloadFileTransferConfig(ctx context.Context) error {
	if err := CheckHostManagement(ctx); err != nil {
		return err
	}
	c := &a.transfers
	c.reload.Lock()
	defer c.reload.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	// A takeover during configuration I/O requires a new publication. Only
	// bindings already present when this reload began can receive its rules.
	c.mu.Lock()
	observed := maps.Clone(c.bindings)
	c.mu.Unlock()
	candidate, err := config.LoadFileTransfer(a.configPath)
	if err != nil {
		return fmt.Errorf("read file transfer configuration: %w", err)
	}
	if candidate.Root != "" {
		if !filepath.IsAbs(candidate.Root) {
			return errors.New("file_transfer.root must be an absolute Host directory")
		}
		root, err := os.OpenRoot(candidate.Root)
		if err != nil {
			return fmt.Errorf("open file_transfer.root: %w", err)
		}
		if err := root.Close(); err != nil {
			return err
		}
	}
	for name, profile := range candidate.SSH {
		if strings.TrimSpace(name) == "" {
			return errors.New("file transfer SSH profile requires a name")
		}
		if _, err := a.managedSSHTransport(profile, candidate.ProfileGrants[name].HostKey); err != nil {
			return fmt.Errorf("invalid file transfer SSH profile %q: %w", name, err)
		}
	}
	profiles, err := compileProfileGrants(candidate)
	if err != nil {
		return err
	}
	channels, err := a.compileChannelFileGrants(candidate.ChannelGrants)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("file transfer service is closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	live, err := a.resolveLiveFileGrants(candidate)
	if err != nil {
		return err
	}
	for id, binding := range c.bindings {
		allowed, configured := channels[id]
		if !configured || observed[id] != binding {
			continue
		}
		if !candidate.ChannelGrants[id].MatchesTarget(binding.channel) {
			return fmt.Errorf("Channel %q file permissions differ from the executing Host's verified target", id)
		}
		if _, duplicate := live[binding.reference]; duplicate {
			return fmt.Errorf("Channel %q has both Channel and live Session file permissions", id)
		}
		live[binding.reference] = allowed
	}
	previous := c.settings
	candidate.LiveSessions = nil
	candidate.ProfileGrants = nil
	candidate.ChannelGrants = nil
	c.settings = candidate
	c.live = live
	c.profiles = profiles
	for _, run := range c.runs {
		if !run.grantRetained(previous, c) {
			run.requestStop("permission_revoked")
		}
	}
	return nil
}

// An admitted worker keeps its original root and endpoint. Revoking either
// permanently cancels its context, even if a later publication restores access.
func (r *transferRun) grantRetained(previous config.FileTransfer, c *transferCoordinator) bool {
	next := c.settings
	if next.Root == "" || filepath.Clean(previous.Root) != filepath.Clean(next.Root) {
		return false
	}
	if name := r.request.SSHProfile; name != "" {
		profile, ok := next.SSH[name]
		grant := c.profiles[name]
		return ok && effectiveFileProfile(previous.SSH[name]) == effectiveFileProfile(profile) && r.profileHostKey == grant.hostKey &&
			(r.owner.local || grant.allowed.allows(r.owner, r.request.Transport, r.request.Direction))
	}
	return r.owner.local && r.request.Transport == "serial" || c.live[r.request.SessionID].allows(r.owner, r.request.Transport, r.request.Direction)
}

func effectiveFileProfile(profile config.FileTransferSSH) config.FileTransferSSH {
	if profile.Port == 0 {
		profile.Port = 22
	}
	return profile
}
