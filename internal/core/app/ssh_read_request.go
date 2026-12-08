package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// ErrSSHReadRequestLimit reports an exhausted review or receipt budget for
// the calling Agent's issuance.
var ErrSSHReadRequestLimit = errors.New("SSH read request limit reached")

// SSHReadRequestInput accepts scope only for creation. Query and cancellation
// use the original ID and derive ownership from the authenticated request.
type SSHReadRequestInput struct {
	Action    string `json:"action"`
	ChannelID string `json:"channel_id,omitempty"`
	Operation string `json:"operation,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

// SSHReadReceipt reports the Agent's decision separately from the current
// read admission. It never exposes target addresses, key paths or credentials.
type SSHReadReceipt struct {
	ID              string    `json:"request_id"`
	Version         int       `json:"version"`
	State           string    `json:"state"`
	Deadline        time.Time `json:"pending_deadline"`
	PermissionSaved bool      `json:"permission_saved"`
	Access          string    `json:"access"`
}

// SSHReadRequest creates, queries or cancels a request for one registered
// issuance. No request opens a connection, reads terminal bytes or grants access.
func (a *Application) SSHReadRequest(ctx context.Context, q SSHReadRequestInput) (SSHReadReceipt, error) {
	client := ClientIdentityFromContext(ctx)
	tag := credentialGeneration(ctx)
	if client.Kind != "agent" || a.logins.executor == "" || requestCredentialUse(ctx) == nil || CheckClientAccess(ctx, ClientConnect) != nil || client.ParentInstanceID != "" {
		return SSHReadReceipt{}, ErrClientPermissionDenied
	}
	if scope, err := a.retainedRegistrationScope(ctx); err != nil || scope != "" {
		return SSHReadReceipt{}, ErrClientPermissionDenied
	}
	ctx = a.CaptureMasterValve(ctx)
	if err := checkCapturedValve(ctx); err != nil {
		return SSHReadReceipt{}, err
	}
	ctx, finish, err := a.beginHostWork(ctx, "")
	if err != nil {
		return SSHReadReceipt{}, err
	}
	defer finish()
	switch q.Action {
	case "create":
		if q.RequestID != "" || !config.ValidChannelID(q.ChannelID) || q.Operation != "terminal.read" {
			return SSHReadReceipt{}, ErrClientPermissionDenied
		}
		if _, _, err := a.ResolveChannelRead(ctx, q.ChannelID, "", ""); err != ErrRequestableSSHRead {
			return SSHReadReceipt{}, ErrClientPermissionDenied
		}
		return a.createSSHReadRequest(ctx, client, tag, q.ChannelID)
	case "status", "cancel":
		if q.RequestID == "" || len(q.RequestID) > 128 || q.ChannelID != "" || q.Operation != "" {
			return SSHReadReceipt{}, ErrClientPermissionDenied
		}
	default:
		return SSHReadReceipt{}, ErrClientPermissionDenied
	}
	a.logins.mu.Lock()
	defer a.logins.mu.Unlock()
	var receipt SSHReadReceipt
	err = a.logins.clients.UpdateSSHAuthority(ctx, client.ID, tag, func(f *config.SSHLoginAuthority) (bool, error) {
		r := f.ReadRequests[q.RequestID]
		if r == nil || r.AgentID != client.ID || r.ExecutorID != a.logins.executor {
			return false, ErrClientPermissionDenied
		}
		version := r.Version
		a.expireReadRequest(r)
		if q.Action == "cancel" && r.State == "pending" {
			r.Record("cancelled", "cancelled", client.ID)
		} else if r.State == "pending" {
			row, ok := a.visibleChannel(ctx, r.Target.ID, "")
			if !ok || !a.sameReadScope(ctx, row, r, f) {
				r.Record("stale", "scope_changed", "host")
			}
		}
		receipt = a.readReceipt(ctx, r, f)
		return version != r.Version, nil
	})
	if err != nil {
		return SSHReadReceipt{}, err
	}
	if err := checkCapturedValve(ctx); err != nil {
		return SSHReadReceipt{}, err
	}
	return receipt, nil
}

func (a *Application) sameReadScope(ctx context.Context, row config.SavedChannel, r *config.SSHReadRequest, f *config.SSHLoginAuthority) bool {
	if row != r.Target {
		return false
	}
	b, digest, err := a.readReviewScope(ctx, row, r.AgentID, r.Generation, f)
	return err == nil && b.generation == r.Registration && digest == r.LoginDigest
}

func (a *Application) expireReadRequest(r *config.SSHReadRequest) {
	if r.State != "pending" {
		return
	}
	if r.HostInstance != a.requestInstance {
		r.Record("stale", "host_restarted", "host")
	} else if !time.Now().Before(r.Deadline) {
		r.Record("expired", "expired", "host")
	}
}

func (a *Application) createSSHReadRequest(ctx context.Context, client session.ClientIdentity, tag, id string) (SSHReadReceipt, error) {
	a.logins.mu.Lock()
	defer a.logins.mu.Unlock()
	var receipt SSHReadReceipt
	err := a.catalog.WithVisibleChannel(ctx, client.ID, tag, id, func(target config.SavedChannel) error {
		return a.logins.clients.UpdateSSHAuthority(ctx, client.ID, tag, func(f *config.SSHLoginAuthority) (bool, error) {
			b, digest, err := a.readReviewScope(ctx, target, client.ID, tag, f)
			if err != nil {
				return false, ErrClientPermissionDenied
			}
			now := time.Now().UTC()
			pending, recent := 0, 0
			changed := false
			var existing *config.SSHReadRequest
			for _, r := range f.ReadRequests {
				if r.ExecutorID != a.logins.executor {
					continue
				}
				version := r.Version
				a.expireReadRequest(r)
				if r.Target.ID == id {
					switch r.State {
					case "pending":
						if r.Registration == b.generation && r.LoginDigest == digest && r.Target == target {
							existing = r
						} else {
							r.Record("stale", "scope_changed", "host")
						}
					case "denied":
						if r.Events[len(r.Events)-1].At.After(now.Add(-10 * time.Minute)) {
							existing = r
						}
					}
				}
				changed = changed || r.Version != version
				if r.Created.After(now.Add(-time.Minute)) {
					recent++
				}
				if r.State == "pending" {
					pending++
				}
			}
			if existing != nil {
				receipt = baseReadReceipt(existing)
				return changed, nil
			}
			if pending >= 8 || recent >= 4 || len(f.ReadRequests) >= 256 {
				return false, ErrSSHReadRequestLimit
			}
			r := &config.SSHReadRequest{
				ID: "AR-" + rand.Text(), Operation: "terminal.read", Lifetime: "until_revoked",
				AgentID: client.ID, AgentName: client.Name, Generation: tag,
				ExecutorID: a.logins.executor, HostInstance: a.requestInstance,
				Target: target, Registration: b.generation, LoginDigest: digest,
				Created: now, Deadline: now.Add(10 * time.Minute),
			}
			if f.ReadRequests[r.ID] != nil {
				return false, errors.New("SSH read request ID collision")
			}
			r.Record("pending", "created", client.ID)
			if f.ReadRequests == nil {
				f.ReadRequests = make(map[string]*config.SSHReadRequest)
			}
			f.ReadRequests[r.ID] = r
			receipt = baseReadReceipt(r)
			return true, nil
		})
	})
	if errors.Is(err, config.ErrRevisionConflict) || errors.Is(err, config.ErrAgentNotFound) {
		err = ErrClientPermissionDenied
	}
	return receipt, err
}

// Caller holds the login publication lock and the catalog/issuance snapshot.
// VerifyLogin checks the established socket against freshly loaded local keys
// and trust settings. Neither operation opens an SSH channel.
func (a *Application) readReviewScope(ctx context.Context, target config.SavedChannel, agent, tag string, f *config.SSHLoginAuthority) (channelBinding, string, error) {
	var zero channelBinding
	grant, ok := a.reviewLogin(target.ID, agent, tag, f)
	if !ok || !grant.Matches(target) {
		return zero, "", ErrClientPermissionDenied
	}
	policy := f.Business[target.ID]
	if policy.Grant != nil && (policy.ExecutorID != a.logins.executor || !policy.Grant.Matches(target) || policy.Grant.Read) {
		return zero, "", ErrClientPermissionDenied
	}
	ref := a.manager.ResourceReference(target.ID)
	if ref == "" || a.verifyChannelTarget(target, ref) != nil {
		return zero, "", ErrClientPermissionDenied
	}
	t, err := sshtransport.New(delegatedSSHSettings(target, grant))
	if err != nil || t.VerifyLogin(a.sshConnections.connection(ref)) != nil {
		return zero, "", ErrClientPermissionDenied
	}
	subject := WithCredentialGeneration(WithClientAccess(WithClientIdentity(context.Background(), session.ClientIdentity{Kind: "agent", ID: agent}), ClientAccess{}), tag)
	a.masterValve.mu.Lock()
	defer a.masterValve.mu.Unlock()
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	b := a.access.bindings[target.ID]
	gen, resource := a.manager.RegistrationIdentity(b.sessionID, ref)
	key := a.connectionFor(ref)
	if ctx.Err() != nil || checkCapturedValve(ctx) != nil || a.masterValve.window == nil || a.access.channelAdmissionLocked(ctx, target.ID, key) != nil {
		return zero, "", ErrClientPermissionDenied
	}
	if b.reference != ref || gen == "" || gen != b.generation || resource != target.ID || a.checkTerminalObservationLocked(subject, b.sessionID, ref, key) != errMissingTerminalRead {
		return zero, "", ErrClientPermissionDenied
	}
	payload, err := json.Marshal([]any{grant, policy, a.masterValve.revision, a.access.channelValves[target.ID].revision, a.access.terminalPolicies[ref].readRevision})
	if err != nil {
		return zero, "", err
	}
	return b, fmt.Sprintf("%x", sha256.Sum256(payload)), nil
}

// The caller holds the login lock. Snapshot the same independent delegation
// used at login without publishing a login or acquiring an SSH connection.
func (a *Application) reviewLogin(id, agent, tag string, f *config.SSHLoginAuthority) (config.SSHLoginGrant, bool) {
	if p := a.logins.current[loginSubject{id, agent}]; p != nil && p.mode == "on-demand" && p.generation == tag && p.epoch == f.Epoch {
		return p.grant, true
	}
	g, ok := f.Grants[id]
	return g, ok
}

func baseReadReceipt(r *config.SSHReadRequest) SSHReadReceipt {
	return SSHReadReceipt{ID: r.ID, Version: r.Version, State: r.State, Deadline: r.Deadline, Access: "not_granted"}
}

func (a *Application) readReceipt(ctx context.Context, r *config.SSHReadRequest, f *config.SSHLoginAuthority) SSHReadReceipt {
	out := baseReadReceipt(r)
	p := f.Business[r.Target.ID]
	out.PermissionSaved = r.State == "approved" && p.Grant != nil && p.Grant.Read && p.Grant.Matches(r.Target) && p.ExecutorID == a.logins.executor
	row, ok := a.visibleChannel(ctx, r.Target.ID, "")
	// Review binds the name shown to the operator while pending. Subsequent
	// admission follows the immutable Channel and pinned account even after a
	// nickname change, including reads authorized by an independent source.
	reviewed := config.ChannelTarget{Endpoint: r.Target.Endpoint, SSHPort: r.Target.SSHPort, SSHHostKey: r.Target.SSHHostKey}
	if !ok || row.Backend != "ssh" || !reviewed.MatchesTarget(row) {
		out.Access = "blocked"
		return out
	}
	_, _, err := a.ResolveChannelRead(ctx, r.Target.ID, "", "")
	if err == nil {
		out.Access = "effective"
		return out
	}
	if !out.PermissionSaved {
		return out
	}
	out.Access = "blocked"
	if !errors.Is(err, ErrRequestableSSHRead) && a.manager.ResourceReference(r.Target.ID) != "" {
		return out
	}
	key := connectionKey("ssh", savedEndpoint(row))
	if a.checkConnectionAccess(context.WithValue(ctx, verifiedChannelKey{}, row.ID), key) != nil || a.checkLoginPause(ctx, key) != nil {
		return out
	}
	if grant, ok := a.reviewLogin(row.ID, r.AgentID, r.Generation, f); ok && grant.Matches(row) {
		t, err := sshtransport.New(delegatedSSHSettings(row, grant))
		ref := a.manager.ResourceReference(row.ID)
		if err == nil && (ref == "" || t.VerifyLogin(a.sshConnections.connection(ref)) == nil) {
			out.Access = "verified_connect_required"
		}
	}
	return out
}
