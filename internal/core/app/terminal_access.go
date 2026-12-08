package app

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func terminalAdministrator(ctx context.Context) bool {
	client := ClientIdentityFromContext(ctx)
	return localOperator(ctx) || client.Kind == "user" && client.ParentInstanceID == "" && CheckClientAccess(ctx, ClientManage) == nil
}

// ErrRequestableSSHRead identifies a missing read grant on a verified live SSH
// Channel visible to the authenticated Agent. It conveys no authority.
var ErrRequestableSSHRead = fmt.Errorf("%w: terminal read permission required", ErrClientPermissionDenied)

// Keep ordinary read denials opaque unless saved-Channel selection also
// establishes visibility and the identity of the original registration.
var errMissingTerminalRead = fmt.Errorf("%w", ErrClientPermissionDenied)

// ErrTerminalWriteGrantRequired means the original registration lacks a current
// raw-write permission for this credential issuance.
var ErrTerminalWriteGrantRequired = fmt.Errorf("%w: terminal write permission required on this registration", ErrClientPermissionDenied)

// ErrTerminalExecGrantRequired means this credential lacks managed command access
// on the selected registration.
var ErrTerminalExecGrantRequired = fmt.Errorf("%w: managed command permission required on this registration", ErrClientPermissionDenied)

// ErrTerminalBootGrantRequired means the credential cannot initiate a managed
// boot operation on this serial registration.
var ErrTerminalBootGrantRequired = fmt.Errorf("%w: boot operation permission required on this registration", ErrClientPermissionDenied)

// ErrRSPGrantRequired means the issuing credential lacks external debugger bridge access on this serial registration.
var ErrRSPGrantRequired = fmt.Errorf("%w: RSP bridge permission required on this registration", ErrClientPermissionDenied)

// Each continuously authorized issuance has one lifetime on this registration.
type terminalGrant struct {
	lifetime context.Context
	revoke   context.CancelFunc
}

type terminalGrantKey struct{}

func requestTerminalGrant(ctx context.Context) *terminalGrant {
	writer, _ := ctx.Value(terminalGrantKey{}).(*terminalGrant)
	return writer
}

func (w *terminalGrant) revoked() bool { return w != nil && w.lifetime.Err() != nil }

// writeTarget already authenticated the principal. A human delegate still has
// to prove its parent's live use and exact target at the Session write gate.
func (a *Application) admitRawWriter(ctx context.Context, ref string) (context.Context, error) {
	if localOperator(ctx) || CheckClientAccess(ctx, ClientManage) == nil {
		return ctx, nil
	}
	a.access.mu.Lock()
	grant := a.access.terminalPolicies[ref].grant(ClientIdentityFromContext(ctx).ID, credentialGeneration(ctx), rawTerminalInput)
	a.access.mu.Unlock()
	if prior := requestTerminalGrant(ctx); grant == nil || (prior != nil && grant != prior) {
		return nil, ErrTerminalWriteGrantRequired
	}
	return context.WithValue(ctx, terminalGrantKey{}, grant), nil
}

type terminalEffect string

const (
	terminalObservation    terminalEffect = "read"
	rawTerminalInput       terminalEffect = "write"
	managedTerminalCommand terminalEffect = "exec"
	bootEntry              terminalEffect = "uboot"
	externalRSPBridge      terminalEffect = "rsp"
)

func (effect terminalEffect) denied() error {
	switch effect {
	case rawTerminalInput:
		return ErrTerminalWriteGrantRequired
	case managedTerminalCommand:
		return ErrTerminalExecGrantRequired
	case externalRSPBridge:
		return ErrRSPGrantRequired
	case bootEntry:
		return ErrTerminalBootGrantRequired
	default:
		return ErrClientPermissionDenied
	}
}

func (p terminalPolicy) grant(client, issuance string, effect terminalEffect) *terminalGrant {
	grant := p.grants[effect][terminalSubject{client, issuance}]
	if issuance == "" || grant == nil || grant.revoked() {
		return nil
	}
	return grant
}

// ResolveChannelWriter captures the verified registration and the continuous
// raw-write grant for a saved Channel request. Use its returned context and
// reference together for admission, control and any subsequent device work.
func (a *Application) ResolveChannelWriter(ctx context.Context, id, nickname string) (context.Context, string, error) {
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return nil, "", err
	}
	ref := a.BoundChannelReference(ctx, id, nickname)
	if ref == "" || !a.matchesRequestRegistration(ctx, ref) {
		return nil, "", ErrClientPermissionDenied
	}
	if !localOperator(ctx) {
		if err := a.validateControlIdentity(ctx, ref); err != nil {
			return nil, "", err
		}
	}
	writer, err := a.admitRawWriter(ctx, ref)
	if err != nil {
		return nil, "", err
	}
	return writer, ref, nil
}

type terminalPolicy struct {
	readRevision uint64 // A grant followed by withdrawal invalidates an older pending review.
	rule         config.TerminalAccessRule
	grants       map[terminalEffect]map[terminalSubject]*terminalGrant
	// An explicit temporary grant on a Channel also approves selecting the
	// command by Channel ID. Imported Session-only command grants keep their
	// existing target visibility. This scope alone cannot authorize a command.
	channelCommands map[terminalSubject]bool
	temporary       context.Context // non-nil for the lifetime of an unbound registration
}

type terminalSubject struct{ id, issuance string }

// revokedOperations reports the observed cancellation of a captured grant
// lifetime. Individual workers report their own completion and partial effects.
func (p terminalPolicy) revokedOperations(id, tag string) []string {
	var fenced []string
	for _, effect := range []terminalEffect{terminalObservation, rawTerminalInput, managedTerminalCommand, bootEntry, externalRSPBridge} {
		if p.grants[effect][terminalSubject{id, tag}].revoked() {
			fenced = append(fenced, "terminal."+string(effect))
		}
	}
	return fenced
}

// Registration references are unique within a Host. Recording even an empty
// permission set makes binding a fence for waits admitted on the temporary Session.
func (p *connectionAccess) publishTerminalPolicyLocked(ref string, rule config.TerminalAccessRule, temporary context.Context) {
	if p.terminalPolicies == nil {
		p.terminalPolicies = make(map[string]terminalPolicy)
	}
	old := p.terminalPolicies[ref]
	closed := false
	for id, v := range p.channelValves {
		if v.closed && p.bindings[id].reference == ref {
			closed = true
			break
		}
	}
	policy := terminalPolicy{rule: rule, temporary: temporary,
		grants: make(map[terminalEffect]map[terminalSubject]*terminalGrant),
	}
	for subject := range old.channelCommands {
		if rule.Exec[subject.id] == subject.issuance {
			if policy.channelCommands == nil {
				policy.channelCommands = make(map[terminalSubject]bool)
			}
			policy.channelCommands[subject] = true
		}
	}
	for effect, manual := range map[terminalEffect]map[string]string{
		terminalObservation: rule.Read, rawTerminalInput: rule.Write, managedTerminalCommand: rule.Exec,
		externalRSPBridge: rule.RSP, bootEntry: rule.UBoot,
	} {
		allowed := make(map[terminalSubject]bool, len(manual))
		for id, tag := range manual {
			allowed[terminalSubject{id, tag}] = true
		}
		for id, active := range p.business[ref] {
			g := active.grant
			if effect == terminalObservation && g.Read || effect == rawTerminalInput && g.Write || effect == managedTerminalCommand && g.Exec {
				allowed[terminalSubject{id, active.generation}] = true
			}
		}
		if closed {
			allowed = nil
		}
		policy.grants[effect] = publishTerminalGrants(old.grants[effect], allowed, old.temporary, temporary)
	}
	policy.readRevision = old.readRevision
	if !maps.Equal(policy.grants[terminalObservation], old.grants[terminalObservation]) {
		policy.readRevision++
	}
	p.terminalPolicies[ref] = policy
	for call := range p.calls {
		if call.readRef != ref || policy.temporary != nil && call.readerID == "" {
			// Local stdio observation of an unbound Session has its own admission.
			continue
		}
		if policy.grant(call.readerID, call.issuance, terminalObservation) == nil {
			call.revoked = ErrClientPermissionDenied
			call.cancel(call.revoked)
		}
	}
}

// Keep a grant's identity across an uninterrupted publication. Cancellation only
// signals users of that operation on this registration.
func publishTerminalGrants(old map[terminalSubject]*terminalGrant, allowed map[terminalSubject]bool, before, temporary context.Context) map[terminalSubject]*terminalGrant {
	if len(old) == 0 && len(allowed) == 0 {
		return nil
	}
	grants := make(map[terminalSubject]*terminalGrant, len(allowed))
	for id, writer := range old {
		if temporary == before && allowed[id] {
			grants[id] = writer
		} else {
			// Cancellation marks the grant immediately. Cleanup callbacks run
			// outside this lock and can affect only their original registration.
			writer.revoke()
		}
	}
	for id := range allowed {
		if grants[id] != nil {
			continue
		}
		parent := temporary
		if parent == nil {
			parent = context.Background()
		}
		lifetime, revoke := context.WithCancel(parent)
		grants[id] = &terminalGrant{lifetime: lifetime, revoke: revoke}
	}
	return grants
}

func (a *Application) checkTerminalObservationLocked(ctx context.Context, id, ref string, key config.ManualConnection) error {
	if current, ok := a.manager.Reference(id); !ok || current != ref {
		return ErrSessionNotFound
	}
	return a.checkTerminalReadPolicyLocked(ctx, ref, key)
}

// An archive from a bound registration still requires its original grant after
// closure. A successor with a different reference cannot authorize those bytes.
func (a *Application) checkTerminalReadPolicyLocked(ctx context.Context, ref string, key config.ManualConnection) error {
	if !manualClient(ctx) && a.access.blocked[key] {
		return ErrManualOnly
	}
	if !manualClient(ctx) {
		if err := a.access.channelAdmissionLocked(ctx, a.access.callChannelLocked(ctx, ref), key); err != nil {
			return err
		}
	}
	if terminalAdministrator(ctx) {
		return nil
	}
	policy, published := a.access.terminalPolicies[ref]
	client := ClientIdentityFromContext(ctx)
	if client.ID == "" && (!published || policy.temporary != nil) && CheckClientAccess(ctx, ClientRead) == nil {
		return nil // explicitly declared local stdio observer
	}
	tag := credentialGeneration(ctx)
	if policy.temporary != nil && policy.temporary.Err() != nil {
		return ErrClientPermissionDenied
	}
	if policy.grant(client.ID, tag, terminalObservation) == nil {
		return errMissingTerminalRead
	}
	return nil
}

func (a *Application) guardTerminalObservation(ctx context.Context, id, ref string, key config.ManualConnection) (context.Context, func() error, error) {
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	return a.guardTerminalObservationLocked(ctx, id, ref, key)
}

func (a *Application) guardTerminalObservationLocked(ctx context.Context, id, ref string, key config.ManualConnection) (context.Context, func() error, error) {
	if err := a.checkTerminalObservationLocked(ctx, id, ref, key); err != nil {
		return nil, nil, err
	}
	if terminalAdministrator(ctx) {
		return ctx, func() error { return nil }, nil
	}
	call := &protectedCall{readRef: ref, readerID: ClientIdentityFromContext(ctx).ID, issuance: credentialGeneration(ctx), manual: manualClient(ctx)}
	if call.readerID != "" {
		call.temporary = a.access.terminalPolicies[ref].temporary
	}
	return a.trackAccessLocked(ctx, key, call)
}

// SetTemporaryTerminalAccess publishes one terminal operation grant on an operator-confirmed
// registration. An empty issuance withdraws the permission for that identity.
func (a *Application) SetTemporaryTerminalAccess(ctx context.Context, id, generation, operation, clientID, issuance string) error {
	if err := CheckHostManagement(ctx); err != nil {
		return err
	}
	if !config.ValidClientID(clientID) || !config.ValidTerminalOperation(operation) {
		return errors.New("invalid terminal permission or credential ID")
	}
	p := &a.access
	p.mu.Lock()
	defer p.mu.Unlock()
	ref, lifetime := a.manager.TemporaryRegistration(id, generation)
	if lifetime == nil {
		return session.ErrResourceBindingConflict
	}
	previous := p.terminalPolicies[ref]
	rule := previous.rule
	if (operation == "uboot" || operation == "rsp") && issuance != "" && a.connectionFor(ref).Transport != "serial" {
		return fmt.Errorf("%s access requires a serial registration", operation)
	}
	selected := terminalRuleOperation(&rule, "terminal."+operation)
	grants := maps.Clone(*selected)
	if issuance == "" {
		if _, found := grants[clientID]; !found {
			return nil
		}
		delete(grants, clientID)
	} else {
		if grants == nil {
			grants = make(map[string]string)
		}
		grants[clientID] = issuance
	}
	*selected = grants
	if err := rule.ValidateGrants(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if lifetime.Err() != nil {
		return session.ErrResourceBindingConflict
	}
	p.publishTemporaryPolicyLocked(ref, rule, lifetime)
	return nil
}

func (p *connectionAccess) publishTemporaryPolicyLocked(ref string, rule config.TerminalAccessRule, lifetime context.Context) {
	if p.terminalPolicies[ref].temporary == nil {
		// A delayed removal callback must leave a subsequent saved policy intact.
		context.AfterFunc(lifetime, func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.terminalPolicies[ref].temporary == lifetime {
				p.publishTerminalPolicyLocked(ref, config.TerminalAccessRule{}, nil)
				delete(p.terminalPolicies, ref)
			}
		})
	}
	p.publishTerminalPolicyLocked(ref, rule, lifetime)
}

// GuardTerminalReadCall admits an adapter's observation before it registers
// presence or prepares a response. Finish fences the whole call, including
// encoding and any repeated reads made while waiting for a specific event.
func (a *Application) GuardTerminalReadCall(ctx context.Context, identifier string) (context.Context, func() error, error) {
	terminal, ref, key, err := a.observerTarget(ctx, identifier)
	if err != nil {
		return nil, nil, err
	}
	ctx = context.WithValue(ctx, guardedRegistrationKey{}, guardedRegistration{a.manager, ref})
	return a.guardTerminalObservation(ctx, terminal.ID(), ref, key)
}

// ResolveChannelRead captures the exact open registration and its cursor
// generation after verifying both the saved target and terminal read access.
// expected is the caller's optional cursor generation. A stale cursor cannot
// receive a grant suggestion. The adapter still checks it on successful reads.
func (a *Application) ResolveChannelRead(ctx context.Context, id, nickname, expected string) (reference, generation string, err error) {
	ref := a.BoundChannelReference(ctx, id, nickname)
	if ref == "" {
		return "", "", ErrClientPermissionDenied
	}
	terminal, _, key, err := a.observerTarget(ctx, ref)
	if err != nil {
		return "", "", err
	}
	a.access.mu.Lock()
	err = a.checkTerminalObservationLocked(ctx, terminal.ID(), ref, key)
	generation, resource := a.manager.RegistrationIdentity(terminal.ID(), ref)
	a.access.mu.Unlock()
	if err != nil {
		if ClientIdentityFromContext(ctx).Kind == "agent" && (err == errMissingTerminalRead || err == ErrManualOnly) {
			// Knowing an ID can select a registration without discovery authority.
			// Only disclose its denial reason after checking this issuance's view.
			row, visible := a.visibleChannel(ctx, id, nickname)
			if visible && row.ID == resource && generation != "" && a.manager.ResourceReference(resource) == ref && a.verifyChannelTarget(row, ref) == nil {
				if err == ErrManualOnly {
					return "", "", err
				}
				if row.Backend == "ssh" && requestCredentialUse(ctx) != nil && (expected == "" || expected == generation) {
					return "", "", ErrRequestableSSHRead
				}
			}
			return "", "", ErrClientPermissionDenied
		}
		return "", "", err
	}
	if generation == "" || resource == "" {
		return "", "", ErrSessionNotFound
	}
	return ref, generation, nil
}

// ReloadChannelTerminalAccess publishes one saved Channel's terminal
// permissions on its executing Host. Removal fences admission immediately and
// schedules cleanup of affected writers. File protocol grants remain independent.
func (a *Application) ReloadChannelTerminalAccess(ctx context.Context, id string) error {
	if err := CheckHostManagement(ctx); err != nil {
		return err
	}
	if !config.ValidChannelID(id) {
		return errors.New("invalid persistent Channel ID")
	}
	p := &a.access
	p.mu.Lock()
	binding, owned := p.bindings[id]
	p.mu.Unlock()
	if !owned {
		return ErrChannelNotOwned
	}
	p.terminalReload.Lock()
	defer p.terminalReload.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	candidate, err := config.LoadTerminalAccess(a.configPath)
	if err != nil {
		return err
	}
	rule, configured := candidate[id]
	if configured {
		saved, err := a.catalog.ByID(id)
		if err != nil {
			return err
		}
		if (len(rule.UBoot) > 0 || len(rule.RSP) > 0) && saved.Backend != "serial" {
			return errors.New("boot and RSP access require a serial Channel")
		}
		if !rule.MatchesTarget(saved) || !rule.MatchesTarget(binding.channel) {
			return errors.New("terminal permissions differ from the saved or verified target")
		}
		if err := rule.ValidateGrants(); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.bindings[id] != binding {
		return ErrChannelNotOwned
	}
	if len(rule.Read) != 0 || len(rule.Write) != 0 || len(rule.Exec) != 0 || len(rule.UBoot) != 0 || len(rule.RSP) != 0 {
		generation, resource := a.manager.RegistrationIdentity(binding.sessionID, binding.reference)
		if generation != binding.generation || resource != id {
			// During final cleanup the owner can still withdraw a subset of
			// existing archive readers. Only a live, verified registration
			// may receive a new or rotated credential.
			if len(rule.Write) != 0 || len(rule.Exec) != 0 || len(rule.UBoot) != 0 || len(rule.RSP) != 0 {
				return ErrChannelNotOwned
			}
			current := p.terminalPolicies[binding.reference].rule.Read
			for reader, tag := range rule.Read {
				if current[reader] != tag {
					return ErrChannelNotOwned
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.publishTerminalPolicyLocked(binding.reference, rule, nil)
	return nil
}
