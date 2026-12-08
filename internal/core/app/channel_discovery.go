package app

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// ChannelInfo is the public metadata projection of a saved resource.
// Connection hints and credentials stay on the operator's machine.
type ChannelInfo struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Backend      string   `json:"backend"`
	Capabilities []string `json:"capabilities"`
	Permissions  []string `json:"permissions"`
	State        string   `json:"state"`
	Availability string   `json:"availability"`
}

// SessionChannelBinding describes a verified catalog association observed by a
// human administrator. An empty ID is a confirmed unbound registration.
type SessionChannelBinding struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// DiscoveryPolicyRequest inspects or changes one issuance's catalog visibility.
// Edits identify the observed Channel and previous value.
type DiscoveryPolicyRequest struct {
	Channel    config.SavedChannel `json:"channel"`
	AgentID    string              `json:"agent_id"`
	Generation string              `json:"credential_generation"`
	Previous   *bool               `json:"previous,omitempty"`
	Visible    *bool               `json:"visible,omitempty"`
}

// ManageDiscoveryPolicy reports catalog visibility independently of device
// rights. Only unrestricted Host management may publish this change.
func (a *Application) ManageDiscoveryPolicy(ctx context.Context, q DiscoveryPolicyRequest) (bool, error) {
	if err := CheckHostManagement(ctx); err != nil {
		return false, err
	}
	if !config.ValidCredentialGeneration(q.Generation) || !config.ValidChannelID(q.Channel.ID) || (q.Previous == nil) != (q.Visible == nil) {
		return false, errors.New("invalid reviewed discovery subject")
	}
	current, err := a.catalog.ByID(q.Channel.ID)
	if err != nil || current != q.Channel {
		return false, ErrChannelNotOwned
	}
	if _, err = a.logins.clients.AgentGrantAuthority(ctx, q.AgentID, q.Generation); err != nil {
		return false, err
	}
	if q.Visible != nil {
		if err := a.catalog.SetReviewedVisibility(ctx, a.logins.clients, current, q.AgentID, q.Generation, *q.Previous, *q.Visible); err != nil {
			return false, err
		}
	}
	rows, err := a.catalog.VisibleTo(q.AgentID, q.Generation)
	for _, row := range rows {
		if row.ID == current.ID {
			return true, nil
		}
	}
	return false, err
}

// OperatorSessionBinding projects only the resource attached to this exact
// registration. A missing result means the authority or evidence is unavailable.
func (a *Application) OperatorSessionBinding(ctx context.Context, row session.SessionInfo) *SessionChannelBinding {
	if !terminalAdministrator(ctx) || ClientIdentityFromContext(ctx).OperationID != "" || ctx.Err() != nil {
		return nil
	}
	gen, id := a.manager.RegistrationIdentity(row.ID, row.Metadata.Reference)
	if gen == "" || gen != row.Generation {
		return nil
	}
	if id == "" {
		return &SessionChannelBinding{}
	}
	saved, err := a.catalog.ByID(id)
	if err != nil || a.verifyChannelTarget(saved, row.Metadata.Reference) != nil {
		return nil
	}
	return &SessionChannelBinding{ID: id, Name: saved.Name}
}

// DiscoverChannels lists only explicitly visible resources of this Host. A
// management credential may inspect all resources. Stdio and delegated
// operation contexts have no independent catalog visibility.
func (a *Application) DiscoverChannels(ctx context.Context) ([]ChannelInfo, error) {
	saved, err := a.visibleChannels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ChannelInfo, 0, len(saved))
	if len(saved) == 0 {
		return out, ctx.Err()
	}
	bound := a.manager.ActiveResourceBindings()
	// Reload replaces the entire immutable map. Capture one publication for this
	// list and release the coordinator lock before looking up any endpoints.
	var live map[string]fileGrant
	owner, identified := resultOwnerFromContext(ctx)
	if identified && CheckClientAccess(ctx, ClientWrite) == nil {
		a.transfers.mu.Lock()
		if a.transfers.fileServiceEnabledLocked() {
			live = a.transfers.live
		}
		a.transfers.mu.Unlock()
	}
	logins := a.visibleLoginGrants(ctx)
	for _, c := range saved {
		ref := bound[c.ID]
		info := a.channelInfo(ctx, c, ref, live[ref], owner)
		if c.Backend == "ssh" && a.logins.clients.Path != "" {
			info.Capabilities = append(info.Capabilities, "channel.connect")
			if g, ok := logins[c.ID]; ok && g.Matches(c) {
				key := connectionKey(c.Backend, savedEndpoint(c))
				channelCtx := context.WithValue(ctx, verifiedChannelKey{}, c.ID)
				if a.checkConnectionAccess(channelCtx, key) == nil && a.checkLoginPause(ctx, key) == nil {
					info.Permissions = append(info.Permissions, "channel.connect")
				}
			}
		}
		out = append(out, info)
	}
	return out, ctx.Err()
}

// visibleChannels returns definitions discoverable by this credential issuance.
func (a *Application) visibleChannels(ctx context.Context) ([]config.SavedChannel, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	client := ClientIdentityFromContext(ctx)
	tag := credentialGeneration(ctx)
	if tag == "" || client.ID == "" || client.ParentInstanceID != "" || a.catalog.Path == "" {
		return nil, nil
	}
	if err := CheckClientAccess(ctx, ClientRead); err != nil {
		return nil, err
	}
	manage := client.Kind == "user" && CheckClientAccess(ctx, ClientManage) == nil
	var saved []config.SavedChannel
	var err error
	if manage {
		saved, err = a.catalog.List()
	} else {
		saved, err = a.catalog.VisibleTo(client.ID, tag)
	}
	if err != nil {
		return nil, errors.New("Host Channel catalog unavailable")
	}
	if !manualClient(ctx) {
		a.access.mu.Lock()
		visible := saved[:0]
		for _, row := range saved {
			if a.access.channelAdmissionLocked(ctx, row.ID, connectionKey(row.Backend, savedEndpoint(row))) == nil {
				visible = append(visible, row)
			}
		}
		a.access.mu.Unlock()
		saved = visible
	}
	return saved, nil
}

// channelInfo combines backend capability declarations with evidence from this
// registration. A published grant cannot create a binding or override a human pause.
func (a *Application) channelInfo(ctx context.Context, saved config.SavedChannel, ref string, grant fileGrant, owner resultOwner) ChannelInfo {
	info := ChannelInfo{
		ID: saved.ID, Name: saved.Name, Type: "terminal", Backend: saved.Backend,
		Capabilities: channelOperations(saved.Backend), Permissions: []string{"channel.discover"},
		State: "unbound", Availability: "no_bound_session",
	}
	if ref == "" || a.verifyChannelTarget(saved, ref) != nil {
		return info
	}
	info.State, info.Availability = "connected", "discovery_only"
	key := a.connectionFor(ref)
	if a.checkConnectionAccess(context.WithValue(ctx, verifiedChannelKey{}, saved.ID), key) != nil {
		return info
	}
	a.access.mu.Lock()
	policy := a.access.terminalPolicies[ref]
	canRead := policy.grant(owner.clientID, owner.credential, terminalObservation) != nil
	writeAllowed := CheckClientAccess(ctx, ClientWrite) == nil
	canWrite := writeAllowed && policy.grant(owner.clientID, owner.credential, rawTerminalInput) != nil
	canExec := writeAllowed && policy.grant(owner.clientID, owner.credential, managedTerminalCommand) != nil
	canBoot := writeAllowed && saved.Backend == "serial" && policy.grant(owner.clientID, owner.credential, bootEntry) != nil
	canRSP := writeAllowed && saved.Backend == "serial" && policy.grant(owner.clientID, owner.credential, externalRSPBridge) != nil
	a.access.mu.Unlock()
	if canRSP {
		info.Permissions = append(info.Permissions, "terminal.rsp")
		info.Availability = "terminal_granted"
	}
	if canBoot {
		info.Permissions = append(info.Permissions, "terminal.uboot")
		info.Availability = "terminal_granted"
	}
	if canExec {
		info.Permissions = append(info.Permissions, "terminal.exec")
		info.Availability = "terminal_granted"
	}
	if canWrite {
		info.Permissions = append(info.Permissions, "terminal.write")
		info.Availability = "terminal_granted"
	}
	if canRead {
		info.Permissions = append(info.Permissions, "terminal.read")
		info.Availability = "terminal_granted"
	}
	permissions := grant.permissionsFor(owner)
	if len(permissions) == 0 {
		return info
	}
	if saved.Backend == "ssh" || manualClient(ctx) || !a.sessionPaused(ref) {
		info.Permissions = append(info.Permissions, permissions...)
		info.Availability = "file_granted"
	}
	return info
}

// ErrChannelDisconnected means the caller may discover a saved Channel but
// there is no current verified binding on this Host.
var ErrChannelDisconnected = errors.New("Channel has no verified connection on this Host")

// ExplainChannelDenial discloses missing connections only to identities with
// explicit catalog visibility. A racing disconnect can change this diagnostic
// snapshot but can never authorize a request.
func (a *Application) ExplainChannelDenial(ctx context.Context, id, nickname string) error {
	if row, ok := a.visibleChannel(ctx, id, nickname); ok {
		ref := a.manager.ResourceReference(row.ID)
		if ref == "" || a.verifyChannelTarget(row, ref) != nil {
			return ErrChannelDisconnected
		}
	}
	return ErrClientPermissionDenied
}

func (a *Application) visibleChannel(ctx context.Context, id, nickname string) (config.SavedChannel, bool) {
	if (id == "") == (nickname == "") {
		return config.SavedChannel{}, false
	}
	rows, err := a.visibleChannels(ctx)
	if err == nil {
		for _, row := range rows {
			if row.ID == id || row.Name == nickname && nickname != "" {
				return row, true
			}
		}
	}
	return config.SavedChannel{}, false
}

// BindSavedChannel records a human-confirmed association with this generation
// of a live terminal. It verifies the configured endpoint and exact registration.
// A catalog nickname, endpoint match or discovery grant alone cannot bind it.
func (a *Application) BindSavedChannel(ctx context.Context, channelID, sessionID, generation string) error {
	return a.bindSavedChannel(ctx, channelID, sessionID, generation, nil)
}

func (a *Application) bindSavedChannel(ctx context.Context, channelID, sessionID, generation string, expected *config.SavedChannel) error {
	if err := checkReleaseAccess(ctx); err != nil {
		return err
	}
	client := ClientIdentityFromContext(ctx)
	if client.ParentInstanceID != "" {
		return ErrClientPermissionDenied
	}
	if client.InstanceID != "" {
		if err := a.validateControlIdentity(ctx, sessionID); err != nil {
			return err
		}
	}
	if a.catalog.Path == "" {
		return errors.New("Host has no saved Channel catalog")
	}
	saved, err := a.catalog.ByID(channelID)
	if err != nil {
		return errors.New("saved Channel unavailable")
	}
	if expected != nil && saved != *expected {
		return config.ErrRevisionConflict
	}
	a.bindMu.Lock()
	defer a.bindMu.Unlock()
	reference, ok := a.manager.Reference(sessionID)
	current, bound := a.manager.RegistrationIdentity(sessionID, reference)
	if !ok || current == "" || current != generation {
		return session.ErrResourceBindingConflict
	}
	if err := a.verifyChannelTarget(saved, reference); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if bound == saved.ID {
		return nil
	}
	peer := saved.SSHHostKey
	if saved.Backend == "serial" {
		peer = a.connectionFor(reference).Endpoint
	}
	release, err := a.catalog.ClaimExecution(saved.ID, saved.Backend, peer)
	if err != nil {
		return err
	}
	connection := a.sshConnections.connection(reference)
	if saved.Backend == "ssh" && connection == nil {
		return errors.Join(session.ErrResourceBindingConflict, release())
	}
	binding := channelBinding{channel: saved, reference: reference, sessionID: sessionID, generation: generation}
	cleanup := func() error { return a.releaseBinding(binding, connection, release) }
	if err := a.installChannelBinding(binding, cleanup); err != nil {
		return errors.Join(err, release())
	}
	return nil
}

// releaseBinding retains the physical reservation through any surviving file
// use and clears only the original registration.
func (a *Application) releaseBinding(b channelBinding, connection *sshtransport.Connection, release func() error) error {
	return a.releaseChannelExecution(b.reference, connection, func() error {
		a.transfers.mu.Lock()
		a.access.mu.Lock()
		delete(a.access.business, b.reference)
		a.transfers.replaceLiveGrantLocked(b.reference, nil)
		delete(a.transfers.manualLive, b.reference)
		a.access.publishTerminalPolicyLocked(b.reference, config.TerminalAccessRule{}, nil)
		delete(a.access.terminalPolicies, b.reference)
		if a.access.bindings[b.channel.ID].reference == b.reference {
			delete(a.access.bindings, b.channel.ID)
		}
		a.access.mu.Unlock()
		a.transfers.mu.Unlock()
		return release()
	})
}

// ErrChannelNotOwned means the addressed Host cannot acknowledge publication on
// the requested Channel because it no longer holds the verified registration.
var ErrChannelNotOwned = errors.New("Host does not own this Channel registration")

// Publish the registration and its initial empty grants under the same policy
// lock. Manager invokes cleanup outside its lock. Failed claims stay with the caller.
func (a *Application) installChannelBinding(binding channelBinding, cleanup func() error) error {
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	if err := a.manager.BindResource(binding.sessionID, binding.generation, binding.channel.ID, cleanup); err != nil {
		return err
	}
	a.publishBindingLocked(binding)
	return nil
}

func (a *Application) publishBindingLocked(binding channelBinding) {
	if a.access.bindings == nil {
		a.access.bindings = make(map[string]channelBinding)
	}
	a.access.bindings[binding.channel.ID] = binding
	a.access.publishTerminalPolicyLocked(binding.reference, config.TerminalAccessRule{}, nil)
}

// A saved ID selects a runtime binding. Current connection facts still have to
// match the saved definition, including the key presented by the SSH peer.
func (a *Application) verifyChannelTarget(saved config.SavedChannel, reference string) error {
	if saved.Backend == "ssh" {
		connection := a.sshConnections.connection(reference)
		if connection == nil {
			return errors.New("Session has no Host-owned SSH connection")
		}
		if saved.SSHHostKey == "" || connection.HostFingerprint() != saved.SSHHostKey {
			return errors.New("saved Channel requires a matching pinned SSH host key")
		}
	}
	if actual := a.connectionFor(reference); actual != connectionKey(saved.Backend, savedEndpoint(saved)) {
		return errors.New("saved Channel and Session endpoints differ")
	}
	return nil
}

func savedEndpoint(saved config.SavedChannel) string {
	if saved.Backend == "ssh" {
		user, host, _ := strings.Cut(saved.Endpoint, "@")
		return user + "@" + net.JoinHostPort(host, strconv.Itoa(saved.SSHPort))
	}
	return saved.Endpoint
}

// BoundChannelReference captures the verified registration for one saved ID or
// exact visible nickname. Knowing an ID does not require catalog discovery;
// both selectors still require independent device authority at admission.
func (a *Application) BoundChannelReference(ctx context.Context, id, nickname string) string {
	if (id == "") == (nickname == "") || len(nickname) > 128 || ctx.Err() != nil || a.catalog.Path == "" {
		return ""
	}
	var saved config.SavedChannel
	if nickname != "" {
		visible, err := a.visibleChannels(ctx)
		if err != nil {
			return ""
		}
		for _, row := range visible {
			if row.Name == nickname {
				saved = row
				break
			}
		}
	} else {
		row, err := a.catalog.ByID(id)
		if err != nil {
			return ""
		}
		saved = row
	}
	ref := a.manager.ResourceReference(saved.ID)
	if ref == "" || a.verifyChannelTarget(saved, ref) != nil {
		return ""
	}
	return ref
}

// fileCheckpointTarget describes the admitted registration. Only a credential
// with management visibility may carry a catalog binding between registrations.
// A delegated client can still resume on its original live registration.
func (a *Application) fileCheckpointTarget(ctx context.Context, id, reference string) CheckpointTarget {
	generation, channelID := a.manager.RegistrationIdentity(id, reference)
	target := CheckpointTarget{Registration: generation}
	if channelID == "" || credentialGeneration(ctx) == "" || ClientIdentityFromContext(ctx).ParentInstanceID != "" || checkReleaseAccess(ctx) != nil {
		return target
	}
	if a.BoundChannelReference(ctx, channelID, "") == reference {
		target.ChannelID = channelID
	}
	return target
}

// ChannelControlProof returns only the control generation for a verified saved
// Channel. A terminal writer, command runner or authorized file client may request it. Each
// device operation must independently establish its own permission.
func (a *Application) ChannelControlProof(ctx context.Context, id, nickname string) (ControlProof, error) {
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return ControlProof{}, err
	}
	ref := a.BoundChannelReference(ctx, id, nickname)
	return a.operationControlProof(ctx, ref, true)
}

// SessionControlProof returns only fencing fields for an authorized operation
// on this registration, including a command granted solely by Session ID.
func (a *Application) SessionControlProof(ctx context.Context, id string) (ControlProof, error) {
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return ControlProof{}, err
	}
	if a == nil || a.manager == nil {
		return ControlProof{}, ErrNilApplicationManager
	}
	ref, _ := a.manager.Reference(strings.TrimSpace(id))
	return a.operationControlProof(ctx, ref, false)
}

func (a *Application) operationControlProof(ctx context.Context, ref string, saved bool) (ControlProof, error) {
	owner, ok := resultOwnerFromContext(ctx)
	if !ok || ref == "" || !a.matchesRequestRegistration(ctx, ref) {
		return ControlProof{}, ErrClientPermissionDenied
	}
	t, _, err := a.controlTarget(ctx, ref)
	if err != nil || !owner.local && a.validateControlIdentity(ctx, ref) != nil {
		return ControlProof{}, ErrClientPermissionDenied
	}
	// Keep grant publication and generation capture in one snapshot. A
	// denied caller cannot distinguish a protected or paused registration.
	a.transfers.mu.Lock()
	defer a.transfers.mu.Unlock()
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return ControlProof{}, err
	}
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return ControlProof{}, err
	}
	if CheckClientAccess(ctx, ClientManage) != nil {
		policy := a.access.terminalPolicies[ref]
		writer := policy.grant(owner.clientID, owner.credential, rawTerminalInput)
		prior := requestTerminalGrant(ctx)
		allowed := writer != nil && (prior == nil || prior == writer)
		if saved {
			allowed = allowed || a.businessCommandGrantLocked(ctx, ref) != nil
		} else {
			for _, effect := range []terminalEffect{managedTerminalCommand, bootEntry, externalRSPBridge} {
				allowed = allowed || policy.grant(owner.clientID, owner.credential, effect) != nil
			}
		}
		if !allowed && (!a.transfers.fileServiceEnabledLocked() || len(a.transfers.live[ref].permissionsFor(owner)) == 0) {
			return ControlProof{}, ErrClientPermissionDenied
		}
	}
	if !manualClient(ctx) && a.access.blocked[a.connectionFor(ref)] {
		return ControlProof{}, ErrManualOnly
	}
	r, err := a.controlLocked(t, ref)
	if err != nil {
		return ControlProof{}, err
	}
	if !manualClient(ctx) && r.view.AIPaused {
		return ControlProof{}, ErrAgentPaused
	}
	return ControlProof{Version: r.view.Version, OperationID: r.view.OperationID}, nil
}
