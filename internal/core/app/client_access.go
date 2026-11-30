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
// The adapter reloads grants for every request. Missing access denotes an
// in-process/stdio caller under the local account's existing trust boundary.
type ClientAccess struct{ Write, Manage bool }

// ClientEffect classifies a use case's minimum authorization independently of
// protocol annotations and actor/source labels.
type ClientEffect uint8

const (
	// ClientRead covers observations and attachment bookkeeping without device
	// writes, lease changes or shared-resource management.
	ClientRead ClientEffect = iota
	// ClientWrite covers device operations and the caller's capability-bound leases.
	ClientWrite
	// ClientManage covers actions affecting other clients or Host configuration.
	ClientManage
	// ClientUnknown rejects an operation whose minimum authorization is undefined.
	ClientUnknown
)

type clientAccessKey struct{}
type localOperatorKey struct{}

// WithLocalOperator identifies a direct action initiated by local CLI composition.
// Externally dispatched requests and authenticated clients retain their own
// identity and grants when this marker is present.
func WithLocalOperator(ctx context.Context) context.Context {
	return context.WithValue(ctx, localOperatorKey{}, true)
}

// checkOpenAccess runs before reading profiles, reserving endpoints or authenticating
// to a device. SSH setup needs the human management grant used by desktop setup.
// Serial automation additionally needs a live instance which can open new targets.
func (a *Application) checkOpenAccess(ctx context.Context, effect ClientEffect) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if effect != ClientWrite && effect != ClientManage {
		return ErrClientPermissionDenied
	}
	client := ClientIdentityFromContext(ctx)
	_, bound := ctx.Value(clientAccessKey{}).(ClientAccess)
	local, _ := ctx.Value(localOperatorKey{}).(bool)
	if local && !bound && !controlExternal(ctx) && client.ID == "" && client.Kind == "" {
		return nil
	}
	if !bound || client.ID == "" || (client.Kind != "user" && client.Kind != "agent") {
		return ErrControlRequired
	}
	if err := CheckClientAccess(ctx, effect); err != nil {
		return err
	}
	if effect == ClientManage {
		if client.Kind != "user" || client.ParentInstanceID != "" {
			return ErrClientPermissionDenied
		}
		// The human desktop connection dialog authenticates without a terminal
		// instance. An instance supplied by another entry must still be live.
		if client.InstanceID == "" {
			return nil
		}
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
	access, bound := ctx.Value(clientAccessKey{}).(ClientAccess)
	switch effect {
	case ClientRead:
		return nil
	case ClientWrite:
		if !bound || access.Write {
			return nil
		}
		return ErrDevicePermissionDenied
	case ClientManage:
		if !bound || access.Manage {
			return nil
		}
	}
	return ErrClientPermissionDenied
}
