package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// ReloadFileTransferConfig applies service settings. Existing temporary grants
// survive only while their root and dedicated profile still match.
func (a *Application) ReloadFileTransferConfig(ctx context.Context) error {
	return a.reloadFileTransfer(ctx, false)
}

// ImportFileGrants replaces the Host's temporary file grants from its own
// configuration as an explicit human authorization, including service settings.
func (a *Application) ImportFileGrants(ctx context.Context) error {
	return a.reloadFileTransfer(ctx, true)
}

func (a *Application) reloadFileTransfer(ctx context.Context, importGrants bool) error {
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
	a.access.mu.Lock()
	observed := maps.Clone(a.access.bindings)
	a.access.mu.Unlock()
	candidate, err := config.LoadFileTransfer(a.configPath)
	if err != nil {
		return fmt.Errorf("read file transfer configuration: %w", err)
	}
	if !importGrants {
		candidate.LiveSessions = nil
		candidate.ProfileGrants = nil
		candidate.ChannelGrants = nil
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
	// File admission takes the transfer lock before checking resource access.
	// Use the same order and hold both through publication.
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	for id, binding := range a.access.bindings {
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
	if !importGrants && previous.Root == candidate.Root && previous.Root != "" {
		maps.Copy(live, c.manualLive)
		for name, grant := range c.profiles {
			if profile, ok := candidate.SSH[name]; ok && effectiveFileProfile(profile) == effectiveFileProfile(previous.SSH[name]) {
				profiles[name] = grant
			}
		}
	}
	candidate.LiveSessions = nil
	candidate.ProfileGrants = nil
	candidate.ChannelGrants = nil
	c.settings = candidate
	c.manualLive = maps.Clone(live)
	for ref, active := range a.access.business {
		live[ref] = combinedFileGrant(live[ref], active, candidate.Root)
	}
	c.live = live
	c.profiles = profiles
	c.cancelRevokedLocked(previous, "")
	return nil
}

// ReloadChannelFileGrant publishes one durable file rule on its current owner.
// Removing the rule withdraws the published file permissions for that binding.
// Host settings and permissions on other resources keep their current values.
func (a *Application) ReloadChannelFileGrant(ctx context.Context, id string) error {
	if err := CheckHostManagement(ctx); err != nil {
		return err
	}
	if !config.ValidChannelID(id) {
		return errors.New("invalid persistent Channel ID")
	}
	c := &a.transfers
	a.access.mu.Lock()
	binding, ok := a.access.bindings[id]
	a.access.mu.Unlock()
	if !ok {
		return ErrChannelNotOwned
	}
	c.reload.Lock()
	defer c.reload.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	candidate, err := config.LoadFileTransfer(a.configPath)
	if err != nil {
		return fmt.Errorf("read file transfer configuration: %w", err)
	}
	if live, ok := candidate.LiveSessions[binding.sessionID]; ok && live.RegistrationGeneration == binding.generation {
		return errors.New("remove the live Session file rule before publishing the Channel rule")
	}
	var allowed fileGrant
	if rule, exists := candidate.ChannelGrants[id]; exists {
		saved, err := a.catalog.ByID(id)
		if err != nil {
			return fmt.Errorf("read saved Channel: %w", err)
		}
		if !rule.MatchesTarget(saved) || !rule.MatchesTarget(binding.channel) {
			return errors.New("Channel file permissions differ from the saved or verified target")
		}
		allowed, err = compileFileGrant(binding.channel.Backend, rule.Allow)
		if err != nil {
			return err
		}
	}
	return a.publishChannelFileGrant(ctx, binding, candidate.Root, allowed)
}

// Configuration I/O ran without the admission lock. Only the registration
// captured before that work may receive its result.
func (a *Application) publishChannelFileGrant(ctx context.Context, binding channelBinding, root string, allowed fileGrant) error {
	c := &a.transfers
	c.mu.Lock()
	defer c.mu.Unlock()
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	if c.closed || a.access.bindings[binding.channel.ID] != binding {
		return ErrChannelNotOwned
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if allowed != nil && (!c.fileServiceEnabledLocked() || filepath.Clean(root) != filepath.Clean(c.settings.Root)) {
		return errors.New("publish the Host transfer root before granting Channel file access")
	}
	c.setTemporaryFileGrantLocked(binding.reference, allowed)
	c.replaceLiveGrantLocked(binding.reference, combinedFileGrant(allowed, a.access.business[binding.reference], c.settings.Root))
	c.cancelRevokedLocked(c.settings, binding.reference)
	return nil
}

func (c *transferCoordinator) setTemporaryFileGrantLocked(ref string, allowed fileGrant) {
	if len(allowed) == 0 {
		delete(c.manualLive, ref)
		return
	}
	if c.manualLive == nil {
		c.manualLive = make(map[string]fileGrant)
	}
	c.manualLive[ref] = allowed
}

func (c *transferCoordinator) stoppingTransfersLocked(id, tag, ref, profile string) []string {
	stopping := []string{}
	if ref == "" && profile == "" {
		return stopping
	}
	for _, run := range c.runs {
		if run.request.SSHProfile != profile || run.request.SessionID != ref || run.owner.clientID != id || run.owner.credential != tag {
			continue
		}
		if s := run.snapshot(); s.State == "running" && s.StopReason == "permission_revoked" {
			stopping = append(stopping, s.ID)
		}
	}
	slices.Sort(stopping)
	return stopping
}

// Observers may still hold the old immutable map after dropping the lock.
func (c *transferCoordinator) replaceLiveGrantLocked(ref string, allowed fileGrant) {
	next := make(map[string]fileGrant, len(c.live)+1)
	maps.Copy(next, c.live)
	if len(allowed) == 0 {
		delete(next, ref)
	} else {
		next[ref] = allowed
	}
	c.live = next
}

// Admission and permission changes share this lock. Cleanup runs on the workers.
func (c *transferCoordinator) cancelRevokedLocked(previous config.FileTransfer, reference string) {
	for _, run := range c.runs {
		if reference != "" && (run.request.SSHProfile != "" || run.request.SessionID != reference) {
			continue
		}
		if !run.grantRetained(previous, c) {
			run.requestStop("permission_revoked")
		}
	}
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
