package app

import (
	"context"
	"errors"
	"fmt"
)

// ErrClientPermissionDenied reports a rejected request before its side effects.
// It does not imply cancellation or rollback of earlier accepted operations.
var ErrClientPermissionDenied = errors.New("client permission denied; ask the local operator to authorize this credential")

// ErrDevicePermissionDenied identifies a missing device grant independently of management access.
var ErrDevicePermissionDenied = fmt.Errorf("%w: device operations are read-only", ErrClientPermissionDenied)

// ClientAccess is trusted adapter authorization for one accepted HTTP request.
// The adapter reloads grants for every request and binds the authenticated
// identity separately. Grants alone cannot establish a principal.
type ClientAccess struct{ Write, Manage bool }

// ClientEffect classifies a use case's minimum authorization independently of
// protocol annotations and actor/source labels.
type ClientEffect uint8

const (
	// ClientUnknown rejects an operation whose minimum authorization is undefined.
	ClientUnknown ClientEffect = iota
	// ClientRead covers observations and attachment bookkeeping without device
	// writes, lease changes or shared-resource management.
	ClientRead
	// ClientWrite covers device operations and the caller's capability-bound leases.
	ClientWrite
	// ClientManage covers actions affecting other clients or Host configuration.
	ClientManage
	// ClientConnect admits an authenticated Agent to an independent login grant check.
	ClientConnect
)

type clientAccessKey struct{}
type localOperatorKey struct{}
type stdioObserverKey struct{}
type credentialGenerationKey struct{}

// A Host inventory crosses target boundaries. A supplied instance must still
// be live and authorized to make calls without a target or an operation.
func (a *Application) checkHostInventoryRead(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := CheckClientAccess(ctx, ClientRead); err != nil {
		return err
	}
	client := ClientIdentityFromContext(ctx)
	if client.ParentInstanceID != "" || client.OperationID != "" {
		return ErrClientPermissionDenied
	}
	if client.InstanceID != "" || ctx.Value(instanceProofKey{}) != nil {
		scope, err := a.verifiedInstanceTarget(ctx)
		if err == nil && scope != "" {
			return ErrClientPermissionDenied
		}
		return err
	}
	return nil
}

// WithCredentialGeneration binds a verified credential issuance to a request.
// Only a trusted authenticator can supply the tag. It conveys no permission.
func WithCredentialGeneration(ctx context.Context, tag string) context.Context {
	return context.WithValue(ctx, credentialGenerationKey{}, tag)
}

func credentialGeneration(ctx context.Context) string {
	tag, _ := ctx.Value(credentialGenerationKey{}).(string)
	return tag
}

// WithLocalOperator identifies a direct action initiated by local CLI composition.
// Externally dispatched requests and authenticated clients retain their own
// identity and grants when this marker is present.
func WithLocalOperator(ctx context.Context) context.Context {
	return context.WithValue(ctx, localOperatorKey{}, true)
}

// WithStdioObserver declares the read-only observations supported by the
// local stdio transport. It cannot grant write access or management authority.
func WithStdioObserver(ctx context.Context) context.Context {
	return context.WithValue(ExternalControl(ctx), stdioObserverKey{}, true)
}

func localOperator(ctx context.Context) bool {
	local, _ := ctx.Value(localOperatorKey{}).(bool)
	return local && !controlExternal(ctx) && ctx.Value(clientAccessKey{}) == nil &&
		ctx.Value(clientContextKey{}) == nil && ctx.Value(instanceProofKey{}) == nil
}

// checkOpenAccess admits operator-selected endpoints and Host profiles before
// configuration or device I/O. A grant on a live terminal cannot select a new target.
func (a *Application) checkOpenAccess(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := CheckClientAccess(ctx, ClientManage); err != nil {
		return err
	}
	if localOperator(ctx) {
		return nil
	}
	client := ClientIdentityFromContext(ctx)
	proof, supplied := ctx.Value(instanceProofKey{}).(InstanceProof)
	// BeginClientCall assigns provenance to the current open. Only delegation
	// or a caller-supplied operation use restricts the caller to another task.
	if client.ParentInstanceID != "" || proof.UseID != "" {
		return ErrClientPermissionDenied
	}
	// The desktop SSH dialog authenticates directly. Verify any instance
	// proof supplied by a caller, including one not yet bound to an identity.
	if client.InstanceID == "" && !supplied {
		return nil
	}
	return a.validateControlIdentity(ctx, "")
}

// WithClientAccess binds an authenticated request's grants. External arguments
// must never be used to construct these grants.
func WithClientAccess(ctx context.Context, access ClientAccess) context.Context {
	return context.WithValue(ctx, clientAccessKey{}, access)
}

// CheckClientAccess rejects insufficient grants before a use case begins. It is
// deliberately separate from lease ownership and in-flight cancellation.
func CheckClientAccess(ctx context.Context, effect ClientEffect) error {
	if u := requestCredentialUse(ctx); u != nil && u.credentialDenied() {
		return ErrClientPermissionDenied
	}
	if err := checkCapturedValve(ctx); err != nil {
		return err
	}
	if u := requestCredentialUse(ctx); u != nil && u.accessDenied() {
		return ErrClientPermissionDenied
	}
	if effect != ClientRead && effect != ClientWrite && effect != ClientManage && effect != ClientConnect {
		return ErrClientPermissionDenied
	}
	if localOperator(ctx) {
		return nil
	}
	access, bound := ctx.Value(clientAccessKey{}).(ClientAccess)
	client := ClientIdentityFromContext(ctx)
	if !bound || client.ID == "" || (client.Kind != "user" && client.Kind != "agent") {
		stdio, _ := ctx.Value(stdioObserverKey{}).(bool)
		if stdio && !bound && client.ID == "" && (client.Kind == "" || client.Kind == "unknown") && effect == ClientRead {
			return nil
		}
		return ErrControlRequired
	}
	switch effect {
	case ClientRead:
		return nil
	case ClientConnect:
		if client.Kind == "agent" && requestCredentialUse(ctx) != nil {
			return nil
		}
	case ClientWrite:
		if access.Write {
			return nil
		}
		return ErrDevicePermissionDenied
	case ClientManage:
		if client.Kind == "user" && access.Manage {
			return nil
		}
	}
	return ErrClientPermissionDenied
}

// CheckHostManagement requires an authenticated human with account-wide
// management authority. A terminal instance, delegation or
// operation cannot supply the authority for Host-wide administrative requests.
func CheckHostManagement(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	client := ClientIdentityFromContext(ctx)
	if client.Kind != "user" || CheckClientAccess(ctx, ClientManage) != nil {
		return ErrClientPermissionDenied
	}
	if client.InstanceID != "" || client.ParentInstanceID != "" || client.OperationID != "" || ctx.Value(instanceProofKey{}) != nil {
		return ErrClientPermissionDenied
	}
	return nil
}

// A retained result belongs to one credential issuance or to the local operator.
// A delegated instance is confined to its own results even when it authenticates
// with its parent's credential. The zero value never authorizes access.
type resultOwner struct {
	clientID, credential, delegation string
	local                            bool
}

func resultOwnerFromContext(ctx context.Context) (resultOwner, bool) {
	if localOperator(ctx) {
		return resultOwner{local: true}, true
	}
	client := ClientIdentityFromContext(ctx)
	tag := credentialGeneration(ctx)
	if client.ID == "" || tag == "" {
		return resultOwner{}, false
	}
	owner := resultOwner{clientID: client.ID, credential: tag}
	if client.ParentInstanceID != "" {
		if client.InstanceID == "" {
			return resultOwner{}, false
		}
		owner.delegation = client.InstanceID
	}
	return owner, true
}
