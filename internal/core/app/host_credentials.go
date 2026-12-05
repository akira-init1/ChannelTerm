package app

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// HostCredentials authenticates requests against the shared registration store
// and fences Agent work on one running HTTP Host. A restart creates a new instance.
type HostCredentials struct {
	application *Application
	store       config.ClientStore
	instance    string
	mu          sync.Mutex
	uses        map[*credentialUse]struct{}
}

// NewHostCredentials creates the shared admission owner for this Host's HTTP routes.
func NewHostCredentials(store config.ClientStore) *HostCredentials {
	return &HostCredentials{store: store, instance: rand.Text(), uses: make(map[*credentialUse]struct{})}
}

// HostCredentials binds credential retirement and write-ceiling withdrawal to
// the volatile approvals in the same serving Host.
func (a *Application) HostCredentials(store config.ClientStore) *HostCredentials {
	h := NewHostCredentials(store)
	h.application = a
	return h
}

type credentialUseKey struct{}
type credentialUse struct {
	window     context.Context // immutable for the original device submission and all retained children
	stopWindow func() bool
	host       *HostCredentials
	generation string
	cancel     context.CancelCauseFunc
	retired    bool // protected by host.mu; survives caller cancellation and release
	admitted   bool // protected by host.mu
}

func requestCredentialUse(ctx context.Context) *credentialUse {
	u, _ := ctx.Value(credentialUseKey{}).(*credentialUse)
	return u
}

// Authenticate returns the bound context and a release function for an accepted
// credential. An unregistered token returns a nil context. Store failures return
// an error. Callers release after the handler returns, including on route denial.
func (h *HostCredentials) Authenticate(ctx context.Context, token string) (context.Context, func(), error) {
	// Register before reading the store. A concurrent retirement either
	// fences this request or has already disabled its authentication.
	tag := config.CredentialGenerationTag(token)
	work, cancel := context.WithCancelCause(ctx)
	use := &credentialUse{host: h, generation: tag, cancel: cancel}
	h.mu.Lock()
	h.uses[use] = struct{}{}
	h.mu.Unlock()
	release := func() {
		use.finish()
		cancel(nil)
	}
	client, ok, err := h.store.Authenticate(token)
	if ok && client.Kind == "agent" {
		h.mu.Lock()
		ok = !use.retired
		use.admitted = ok
		h.mu.Unlock()
		ctx = context.WithValue(work, credentialUseKey{}, use)
	}
	if !ok || err != nil {
		release()
		return nil, nil, err
	}
	if client.Kind != "agent" {
		release()
		release = func() {}
	}
	ctx = WithCredentialGeneration(ctx, tag)
	ctx = WithClientAccess(ctx, ClientAccess{Write: client.WriteAllowed || client.Kind == "user", Manage: client.Kind == "user"})
	ctx = WithClientIdentity(ctx, session.ClientIdentity{ID: client.ID, Name: client.Name, Kind: client.Kind})
	return ctx, release, nil
}

// Guarded work can outlive the original HTTP call. Acquire its own entry
// before releasing the parent so retirement and ownership transfer serialize.
func (u *credentialUse) retain(cancel context.CancelCauseFunc) (*credentialUse, error) {
	return u.retainWindow(cancel, u.window)
}

func (u *credentialUse) retainWindow(cancel context.CancelCauseFunc, window context.Context) (*credentialUse, error) {
	h := u.host
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, held := h.uses[u]; !held || !u.admitted || u.retired {
		return nil, ErrClientPermissionDenied
	}
	if window != nil && window.Err() != nil {
		return nil, ErrValveClosed
	}
	child := &credentialUse{host: h, generation: u.generation, cancel: cancel, admitted: true, window: window}
	if window != nil {
		child.stopWindow = context.AfterFunc(window, func() { cancel(ErrValveClosed) })
	}
	h.uses[child] = struct{}{}
	return child, nil
}

func (u *credentialUse) finish() bool {
	h := u.host
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.uses, u)
	if u.stopWindow != nil {
		u.stopWindow()
	}
	return u.retired
}

func (u *credentialUse) accessDenied() bool {
	return u.credentialDenied() || u.window != nil && u.window.Err() != nil
}

// The caller may still receive its own confirmed input count after the valve
// closed, but a retired issuance cannot receive any of the guarded response.
func (u *credentialUse) credentialDenied() bool {
	u.host.mu.Lock()
	defer u.host.mu.Unlock()
	_, held := u.host.uses[u]
	return !held || u.retired
}

// HostRetirement describes outstanding HTTP requests and guarded operations
// on this runtime at publication. Device recovery can continue after they exit.
type HostRetirement struct {
	HostInstance string `json:"host_instance"`
	Generation   string `json:"credential_generation"`
	PendingUses  int    `json:"pending_uses"`
}

// ErrCredentialActive rejects enforcement against a currently valid issuance.
var ErrCredentialActive = errors.New("credential generation is still active")

// ManageAgent publishes a committed credential retirement to this runtime.
// Explicit enforcement repeats that publication on a Host sharing the store
// and reports its own pending uses. It never retires a current credential.
func (h *HostCredentials) ManageAgent(ctx context.Context, q AgentRequest) (AgentResult, error) {
	if q.Action == "enforce_retirement" {
		if err := CheckHostManagement(ctx); err != nil {
			return AgentResult{}, err
		}
		if q.ID != "" || q.Product != "" || q.Name != "" || q.Revision != "" || !config.ValidCredentialGeneration(q.Generation) {
			return AgentResult{}, errors.New("expected only a retired credential generation")
		}
		active, err := h.store.GenerationActive(q.Generation)
		if err != nil {
			return AgentResult{}, err
		}
		if active {
			return AgentResult{}, ErrCredentialActive
		}
		if err := ctx.Err(); err != nil {
			return AgentResult{}, err
		}
		return AgentResult{HostRetirement: h.retire(q.Generation)}, nil
	}
	result, err := ManageAgent(ctx, h.store, q)
	if err == nil && q.Action == "revoke_write" && h.application != nil {
		h.application.endAgentCollaborations(q.ID, "")
	}
	if change := result.RegistrationChange; err == nil && change != nil && change.RetiredGeneration != "" {
		h.retire(change.RetiredGeneration)
	}
	return result, err
}

func (h *HostCredentials) retire(generation string) *HostRetirement {
	status := &HostRetirement{HostInstance: h.instance, Generation: generation}
	var cancels []context.CancelCauseFunc
	h.mu.Lock()
	for use := range h.uses {
		if use.generation == generation {
			if use.admitted {
				status.PendingUses++
			}
			use.retired = true
			cancels = append(cancels, use.cancel)
		}
	}
	h.mu.Unlock()
	if h.application != nil {
		h.application.endAgentCollaborations("", generation)
	}
	for _, cancel := range cancels {
		cancel(ErrClientPermissionDenied)
	}
	return status
}
