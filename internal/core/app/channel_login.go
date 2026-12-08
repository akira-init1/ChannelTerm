package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// ChannelLoginPolicy is a management request for one Agent issuance. The
// optional SSH settings are a complete independently reviewed target.
type ChannelLoginPolicy struct {
	ChannelID  string                `json:"channel_id"`
	AgentID    string                `json:"agent_id"`
	Generation string                `json:"credential_generation"`
	ExecutorID string                `json:"executor_id,omitempty"`
	Mode       string                `json:"mode"`
	Login      *config.SSHLoginGrant `json:"login,omitempty"`
}

type loginSubject struct{ channel, agent string }

type publishedLogin struct {
	mode, generation, epoch string
	grant                   config.SSHLoginGrant
	lifetime                context.Context
	revoke                  context.CancelFunc
}

type channelLogins struct {
	clients  config.ClientStore
	executor string
	// Serialize publication with admission. No device I/O or cleanup waits
	// may run under this lock.
	mu      sync.Mutex
	current map[loginSubject]*publishedLogin
}

// SetChannelLoginPolicy publishes a complete replacement on the addressed Host.
// Manual withdraws only this subject's login. Existing business grants and
// independently authorized work on an established connection have separate lifetimes.
func (a *Application) SetChannelLoginPolicy(ctx context.Context, q ChannelLoginPolicy) error {
	if err := CheckHostManagement(ctx); err != nil {
		return err
	}
	ctx, done, err := a.beginHostWork(ctx, "")
	if err != nil {
		return err
	}
	defer done()
	l := &a.logins
	if l.clients.Path == "" || q.ExecutorID != l.executor || q.Mode == "persistent" && l.executor == "" {
		return errors.New("login policy requires the addressed execution Host")
	}
	if !config.ValidChannelID(q.ChannelID) || !config.ValidClientID(q.AgentID) || !config.ValidCredentialGeneration(q.Generation) {
		return errors.New("login policy requires a Channel ID, Agent ID and credential issuance")
	}
	switch q.Mode {
	case "manual":
		if q.Login != nil {
			return errors.New("manual mode accepts no SSH login settings")
		}
	case "on-demand", "persistent":
		if q.Login == nil || q.Login.Validate(q.ChannelID) != nil {
			return errors.New("automatic login requires explicit pinned SSH settings")
		}
		saved, err := a.catalog.ByID(q.ChannelID)
		if err != nil || !q.Login.Matches(saved) {
			return errors.New("login policy does not match the saved SSH target")
		}
	default:
		return errors.New("login mode must be manual, on-demand or persistent")
	}
	key := loginSubject{q.ChannelID, q.AgentID}
	l.mu.Lock()
	defer l.mu.Unlock()
	// Bind the change to the reviewed issuance even when a durable rule is
	// being removed. Retirement independently withdraws that issuance's file.
	var epoch string
	if q.Mode == "on-demand" {
		var err error
		epoch, err = l.clients.EnsureLoginEpoch(ctx, q.AgentID, q.Generation)
		if err != nil {
			return err
		}
	}
	if l.executor != "" {
		var durable *config.SSHLoginGrant
		if q.Mode == "persistent" {
			durable = q.Login
		}
		if err := l.clients.SetLoginDelegation(ctx, q.AgentID, q.Generation, q.ChannelID, durable); err != nil {
			// A failed directory sync can follow a successful replacement.
			// Fence the old in-memory lifetime if its issuance matches.
			if prior := l.current[key]; prior != nil && prior.generation == q.Generation {
				l.publishLocked(key, "", "", "", nil)
			}
			return err
		}
	} else if q.Mode == "manual" {
		_, err := l.clients.LoginDelegations(ctx, q.AgentID, q.Generation)
		if err != nil {
			return config.ErrAgentNotFound
		}
	}
	l.publishLocked(key, q.Generation, q.Mode, epoch, q.Login)
	return nil
}

// Preserve continuously valid work when an operator republishes the same
// authority. A change of scope invalidates only this subject's active setups.
func (l *channelLogins) publishLocked(key loginSubject, generation, mode, epoch string, grant *config.SSHLoginGrant) *publishedLogin {
	if old := l.current[key]; old != nil {
		if grant != nil && old.generation == generation && old.grant == *grant && (old.mode != mode || old.epoch == epoch) {
			old.mode, old.epoch = mode, epoch
			return old
		}
		old.revoke()
		delete(l.current, key)
	}
	if grant == nil {
		return nil
	}
	lifetime, revoke := context.WithCancel(context.Background())
	p := &publishedLogin{mode: mode, epoch: epoch, generation: generation, grant: *grant, lifetime: lifetime, revoke: revoke}
	if l.current == nil {
		l.current = make(map[loginSubject]*publishedLogin)
	}
	l.current[key] = p
	return p
}

// admission reads durable authority only on a new request. A restart has no
// transient grants, Sessions, control proofs or device work to resume.
func (l *channelLogins) admission(ctx context.Context, key loginSubject, tag string) (*publishedLogin, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.clients.Path == "" || ctx.Err() != nil {
		return nil, ErrClientPermissionDenied
	}
	authority, err := l.clients.LoginDelegations(ctx, key.agent, tag)
	if err != nil {
		return nil, ErrClientPermissionDenied
	}
	return l.admitSnapshotLocked(key, tag, authority)
}

// The same snapshot can attest both the connecting issuance and a separately
// approved business scope at final registration publication.
func (l *channelLogins) admitSnapshotLocked(key loginSubject, tag string, authority config.SSHLoginAuthority) (*publishedLogin, error) {
	if p := l.current[key]; p != nil && p.mode == "on-demand" && p.generation == tag && p.epoch != "" && p.epoch == authority.Epoch {
		return p, nil
	}
	if grant, ok := authority.Grants[key.channel]; l.executor != "" && ok {
		return l.publishLocked(key, tag, "persistent", "", &grant), nil
	}
	return nil, ErrClientPermissionDenied
}

// visibleLoginGrants snapshots the current issuance once for a directory list.
// Projection never loads SSH keys or initiates a connection.
func (a *Application) visibleLoginGrants(ctx context.Context) map[string]config.SSHLoginGrant {
	l := &a.logins
	client := ClientIdentityFromContext(ctx)
	if l.clients.Path == "" || client.ParentInstanceID != "" || CheckClientAccess(ctx, ClientConnect) != nil {
		return nil
	}
	if scope, err := a.retainedRegistrationScope(ctx); err != nil || scope != "" {
		return nil
	}
	tag := credentialGeneration(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()
	authority, err := l.clients.LoginDelegations(ctx, client.ID, tag)
	if err != nil {
		return nil
	}
	var grants map[string]config.SSHLoginGrant
	if l.executor != "" {
		grants = authority.Grants
	}
	for key, p := range l.current {
		if key.agent == client.ID && p.mode == "on-demand" && p.generation == tag && p.epoch != "" && p.epoch == authority.Epoch {
			if grants == nil {
				grants = make(map[string]config.SSHLoginGrant)
			}
			grants[key.channel] = p.grant
		}
	}
	return grants
}

// ConnectSavedSSH opens or joins a pinned SSH registration under an explicit
// connection-only delegation. It returns no terminal data, resize capability,
// control proof or task. Every subsequent operation has independent admission.
func (a *Application) ConnectSavedSSH(ctx context.Context, channelID string) (reused bool, err error) {
	client := ClientIdentityFromContext(ctx)
	tag := credentialGeneration(ctx)
	if !config.ValidChannelID(channelID) || client.Kind != "agent" || client.ParentInstanceID != "" ||
		requestCredentialUse(ctx) == nil || CheckClientAccess(ctx, ClientConnect) != nil {
		return false, ErrClientPermissionDenied
	}
	if scope, err := a.retainedRegistrationScope(ctx); err != nil || scope != "" {
		return false, ErrClientPermissionDenied
	}
	key := loginSubject{channelID, client.ID}
	permit, err := a.logins.admission(ctx, key, tag)
	if err != nil {
		return false, err
	}
	ctx, finish, err := a.beginHostWork(ctx, "")
	if err != nil {
		return false, err
	}
	defer finish()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(permit.lifetime, cancel)
	defer func() { stop(); cancel() }()
	saved, err := a.catalog.ByID(channelID)
	if err != nil || !permit.grant.Matches(saved) {
		return false, ErrClientPermissionDenied
	}
	endpoint := connectionKey("ssh", savedEndpoint(saved))
	ctx = context.WithValue(ctx, verifiedChannelKey{}, saved.ID)
	ctx, endAccess, err := a.guardConnection(ctx, endpoint)
	if err != nil {
		return false, err
	}
	defer func() {
		if denied := endAccess(); denied != nil {
			reused, err = false, denied
		}
	}()
	if err := a.checkLoginPause(ctx, endpoint); err != nil {
		return false, err
	}
	check := func(ctx context.Context) error {
		// A login needs no interactive instance, but a request that supplied
		// one remains constrained by its original lifetime and delegation.
		if scope, err := a.retainedRegistrationScope(ctx); err != nil || scope != "" {
			return ErrClientPermissionDenied
		}
		current, err := a.logins.admission(ctx, key, tag)
		if err != nil || current != permit || permit.lifetime.Err() != nil || CheckClientAccess(ctx, ClientConnect) != nil {
			return ErrClientPermissionDenied
		}
		row, err := a.catalog.ByID(channelID)
		if err != nil || !permit.grant.Matches(row) {
			return ErrClientPermissionDenied
		}
		if err := a.checkLoginPause(ctx, endpoint); err != nil {
			return err
		}
		return ctx.Err()
	}
	settings := delegatedSSHSettings(saved, permit.grant)
	settings.AcquirePeer = func(peer, address string) (func() error, error) {
		if err := check(ctx); err != nil {
			return nil, err
		}
		return a.sshOwner.Acquire(peer, address)
	}
	t, err := sshtransport.New(settings)
	if err != nil {
		return false, errors.New("delegated SSH identity or trust database unavailable")
	}
	return a.openBoundSSH(ctx, saved, t, permit, check)
}

func delegatedSSHSettings(saved config.SavedChannel, grant config.SSHLoginGrant) sshtransport.Config {
	user, host, _ := strings.Cut(saved.Endpoint, "@")
	return sshtransport.Config{User: user, Host: host, Port: saved.SSHPort, PrivateKeyPath: grant.PrivateKey,
		KnownHostsPath: grant.KnownHosts, HostKeyFingerprint: saved.SSHHostKey, LoginKeyFingerprint: grant.ClientKey,
		KeepAliveInterval: 15 * time.Second}
}

// Endpoint coordination coalesces concurrent manual and delegated requests.
// Only the creating goroutine takes the catalog claim; it is transferred to
// the registration in the same Manager publication as the physical owner.
func (a *Application) openBoundSSH(ctx context.Context, saved config.SavedChannel, t *sshtransport.Transport, permit *publishedLogin, check func(context.Context) error) (bool, error) {
	var release func() error
	var owner *sshtransport.Connection
	binding := func(info session.SessionInfo) channelBinding {
		return channelBinding{channel: saved, reference: info.Metadata.Reference, sessionID: info.ID, generation: info.Generation}
	}
	claim := session.ResourceClaim{ID: saved.ID, Admit: func() error {
		if permit.lifetime.Err() != nil {
			return ErrClientPermissionDenied
		}
		if err := CheckClientAccess(ctx, ClientConnect); err != nil {
			return err
		}
		return ctx.Err()
	}, Release: func(info session.SessionInfo) error {
		return a.releaseBinding(binding(info), owner, release)
	}}
	info, created, err := a.manager.OpenBound(ctx, session.SessionMetadata{Transport: "ssh", Endpoint: t.Endpoint(), Label: saved.Name}, t.Endpoint(), claim,
		func(ctx context.Context) (session.Session, error) {
			if err := check(ctx); err != nil {
				return nil, err
			}
			id, err := allocateSessionID(ctx, a.manager, newSessionID)
			if err != nil {
				return nil, err
			}
			release, err = a.catalog.ClaimExecution(saved.ID, "ssh", saved.SSHHostKey)
			if err != nil {
				return nil, err
			}
			terminal, connection, err := openSSHShell(ctx, id, t)
			owner = connection
			if err == nil {
				err = check(ctx)
			}
			return terminal, err
		}, func(info session.SessionInfo) { a.sshConnections.register(info, owner) })
	if !created && release != nil {
		err = errors.Join(err, release())
	}
	if err != nil {
		return false, err
	}
	ref := info.Metadata.Reference
	if err := t.VerifyLogin(a.sshConnections.connection(ref)); err != nil {
		return false, err
	}
	a.access.mu.Lock()
	gen, channel := a.manager.RegistrationIdentity(info.ID, ref)
	if gen == info.Generation && channel == saved.ID && a.access.bindings[channel].reference != ref {
		a.publishBindingLocked(binding(info))
	}
	a.access.mu.Unlock()
	if gen != info.Generation || channel != saved.ID {
		return false, session.ErrResourceBindingConflict
	}
	if err := check(ctx); err != nil {
		return false, err
	}
	if err := a.activateSSHBusiness(ctx, binding(info), permit); err != nil {
		return false, err
	}
	return !created, nil
}
