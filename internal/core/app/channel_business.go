package app

import (
	"context"
	"errors"
	"maps"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// A verified Agent connect activates only this issuance on the captured
// registration. Manual grants keep their own publication and lifetime.
type activeBusinessGrant struct {
	generation string
	grant      config.SSHBusinessGrant
}

// SetSSHBusinessPolicy replaces one protected delegation on its designated
// executor. An active registration loses withdrawn effects immediately. A
// fresh verified connect is required to activate newly approved operations.
func (a *Application) SetSSHBusinessPolicy(ctx context.Context, q config.SSHBusinessPolicy) error {
	if err := CheckHostManagement(ctx); err != nil {
		return err
	}
	if err := q.Validate(); err != nil {
		return err
	}
	l := &a.logins
	if l.executor == "" || q.ExecutorID != l.executor || l.clients.Path == "" {
		return errors.New("business policy requires its designated execution Host")
	}
	ctx, done, err := a.beginHostWork(ctx, "")
	if err != nil {
		return err
	}
	defer done()
	l.mu.Lock()
	defer l.mu.Unlock()
	if q.Grant != nil {
		saved, err := a.catalog.ByID(q.ChannelID)
		if err != nil || !q.Grant.Matches(saved) {
			return errors.New("business policy does not match the saved SSH target")
		}
		if q.Grant.Root != "" {
			a.transfers.mu.Lock()
			ok := a.transfers.fileServiceEnabledLocked() && a.transfers.settings.Root == q.Grant.Root
			a.transfers.mu.Unlock()
			if !ok {
				return errors.New("business file permissions require the current Host transfer root")
			}
		}
	}
	err = l.clients.SetBusinessDelegation(ctx, q)
	// A directory sync failure may follow the atomic replacement. Fence this
	// issuance's live business rights on uncertain publication.
	if err != nil {
		q.Grant = nil
	}
	a.transfers.mu.Lock()
	defer a.transfers.mu.Unlock()
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	b := a.access.bindings[q.ChannelID]
	prior, active := a.access.business[b.reference][q.AgentID]
	if active && prior.generation == q.Generation {
		a.publishBusinessLocked(b, q.AgentID, q.Generation, retainedBusiness(prior.grant, q.Grant))
	}
	return err
}

// Retain only continuously approved effects while a registration or surviving
// file worker is active. A change of account or peer withdraws every effect.
func retainedBusiness(old config.SSHBusinessGrant, next *config.SSHBusinessGrant) *config.SSHBusinessGrant {
	if next == nil || old.Endpoint != next.Endpoint || old.Port != next.Port || old.HostKey != next.HostKey {
		return nil
	}
	old.Read = old.Read && next.Read
	old.Write = old.Write && next.Write
	old.Exec = old.Exec && next.Exec
	sameRoot := old.Root == next.Root
	old.SFTPSend = sameRoot && old.SFTPSend && next.SFTPSend
	old.SFTPReceive = sameRoot && old.SFTPReceive && next.SFTPReceive
	old.SCPSend = sameRoot && old.SCPSend && next.SCPSend
	old.SCPReceive = sameRoot && old.SCPReceive && next.SCPReceive
	if !old.SFTPSend && !old.SFTPReceive && !old.SCPSend && !old.SCPReceive {
		old.Root = ""
		if !old.Read && !old.Exec && !old.Write {
			return nil
		}
	}
	return &old
}

// Activation serializes the protected snapshot with management replacement,
// then compares the exact live registration under the ordinary admission locks.
func (a *Application) activateSSHBusiness(ctx context.Context, b channelBinding, permit *publishedLogin) error {
	l := &a.logins
	if l.executor == "" {
		return nil
	}
	id, tag := ClientIdentityFromContext(ctx).ID, credentialGeneration(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()
	if permit.lifetime.Err() != nil || CheckClientAccess(ctx, ClientConnect) != nil {
		return ErrClientPermissionDenied
	}
	authority, err := l.clients.LoginDelegations(ctx, id, tag)
	if err != nil {
		return ErrClientPermissionDenied
	}
	current, err := l.admitSnapshotLocked(loginSubject{b.channel.ID, id}, tag, authority)
	if err != nil || current != permit {
		return ErrClientPermissionDenied
	}
	policy := authority.Business[b.channel.ID]
	var grant *config.SSHBusinessGrant
	if policy.Grant != nil && policy.AgentID == id && policy.ExecutorID == l.executor && policy.Grant.Matches(b.channel) {
		grant = policy.Grant
	}
	a.transfers.mu.Lock()
	defer a.transfers.mu.Unlock()
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	gen, channel := a.manager.RegistrationIdentity(b.sessionID, b.reference)
	if gen != b.generation || channel != b.channel.ID || a.access.bindings[channel].reference != b.reference {
		return session.ErrResourceBindingConflict
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if grant != nil && grant.Read {
		for _, r := range authority.ReadRequests {
			if r.State != "approved" || r.ExecutorID != l.executor || r.Target.ID != b.channel.ID || !grant.Matches(r.Target) {
				continue
			}
			if !r.Activated {
				// Record first activation before publishing its volatile projection.
				// Keep the original registration fenced throughout publication.
				if err := l.clients.UpdateSSHAuthority(ctx, id, tag, func(f *config.SSHLoginAuthority) (bool, error) {
					current := f.ReadRequests[r.ID]
					p := f.Business[b.channel.ID]
					if current == nil || current.State != "approved" || p.Grant == nil || *p.Grant != *grant || p.ExecutorID != l.executor {
						return false, ErrGrantReviewChanged
					}
					if current.Activated {
						return false, nil
					}
					current.Activated = true
					current.Record("approved", "activation_admitted", id)
					return true, nil
				}); err != nil {
					return err
				}
			}
			break
		}
	}
	a.publishBusinessLocked(b, id, tag, grant)
	return nil
}

// RecheckBusinessAccess fences a live projection when credential retirement
// was performed offline and ordinary registration files were subsequently
// restored. Only previously activated grants can be narrowed at this boundary.
func (a *Application) RecheckBusinessAccess(ctx context.Context) error {
	l := &a.logins
	if l.executor == "" {
		return nil
	}
	id, tag := ClientIdentityFromContext(ctx).ID, credentialGeneration(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()
	a.access.mu.Lock()
	var bindings []channelBinding
	for _, b := range a.access.bindings {
		if p, ok := a.access.business[b.reference][id]; ok && p.generation == tag {
			bindings = append(bindings, b)
		}
	}
	a.access.mu.Unlock()
	if len(bindings) == 0 {
		return nil
	}
	authority, err := l.clients.LoginDelegations(ctx, id, tag)
	if err != nil {
		return ErrClientPermissionDenied
	}
	a.transfers.mu.Lock()
	defer a.transfers.mu.Unlock()
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	for _, b := range bindings {
		if a.access.bindings[b.channel.ID] != b {
			continue
		}
		prior := a.access.business[b.reference][id]
		p := authority.Business[b.channel.ID]
		if p.AgentID != id || p.ExecutorID != l.executor {
			p.Grant = nil
		}
		a.publishBusinessLocked(b, id, tag, retainedBusiness(prior.grant, p.Grant))
	}
	return nil
}

// Both admission locks are held in transfer-before-access order. The same
// publication fences queued terminal writes and signals affected file workers.
func (a *Application) publishBusinessLocked(b channelBinding, id, tag string, g *config.SSHBusinessGrant) {
	if a.access.setActiveBusinessLocked(b.reference, id, tag, g) {
		a.publishChannelGrantsLocked(b.reference, a.access.terminalPolicies[b.reference].rule)
	}
}

// Change the protected projection without publishing an intermediate union.
// A management revocation may also remove a registration grant in the same change.
func (p *connectionAccess) setActiveBusinessLocked(ref, id, tag string, g *config.SSHBusinessGrant) bool {
	active := p.business[ref]
	prior, exists := active[id]
	if g == nil {
		if !exists || prior.generation != tag {
			return false
		}
		delete(active, id)
		if len(active) == 0 {
			delete(p.business, ref)
		}
	} else {
		next := activeBusinessGrant{tag, *g}
		if prior == next {
			return false
		}
		if active == nil {
			active = make(map[string]activeBusinessGrant)
			if p.business == nil {
				p.business = make(map[string]map[string]activeBusinessGrant)
			}
			p.business[ref] = active
		}
		active[id] = next
	}
	return true
}

func (a *Application) publishChannelGrantsLocked(ref string, rule config.TerminalAccessRule) {
	a.access.publishTerminalPolicyLocked(ref, rule, nil)
	c := &a.transfers
	c.replaceLiveGrantLocked(ref, combinedFileGrant(c.manualLive[ref], a.access.business[ref], c.settings.Root))
	c.cancelRevokedLocked(c.settings, ref)
}

func combinedFileGrant(manual fileGrant, active map[string]activeBusinessGrant, root string) fileGrant {
	if len(active) == 0 {
		return manual
	}
	allowed := make(fileGrant, len(manual))
	maps.Copy(allowed, manual)
	for id, p := range active {
		g := p.grant
		if g.Root == "" || g.Root != root {
			continue
		}
		add := func(protocol, direction string, enabled bool) {
			if enabled {
				allowed[config.FilePermission{ClientID: id, CredentialGeneration: p.generation, Protocol: protocol, Direction: direction}] = true
			}
		}
		add("sftp", "send", g.SFTPSend)
		add("sftp", "receive", g.SFTPReceive)
		add("scp", "send", g.SCPSend)
		add("scp", "receive", g.SCPReceive)
	}
	return allowed
}
