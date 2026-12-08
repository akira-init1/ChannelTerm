package app

import (
	"context"
	"errors"
	"sync"
)

// ErrValveClosed denies automated device access on the executing Host.
var ErrValveClosed = errors.New("AI device access is closed on this Host")

// ValveStatus describes admission at publication. It does not attest to device cleanup.
type ValveStatus struct {
	Scope string `json:"scope"`
	Open  bool   `json:"open"`
}

// A nil window is closed. Each opening has a distinct lifetime so a delayed
// request or retained worker can never mistake a later opening for its own.
type masterValve struct {
	mu       sync.Mutex
	window   context.Context
	revision uint64 // Fences pending human reviews across a close/open pair.
	close    context.CancelFunc
}

// ManageMasterValve reads or changes this Host's volatile device-access veto.
// Only an authenticated, unscoped human administrator can manage admission.
func (a *Application) ManageMasterValve(ctx context.Context, action string) (ValveStatus, error) {
	if err := CheckHostManagement(ctx); err != nil {
		return ValveStatus{}, err
	}
	v := &a.masterValve
	v.mu.Lock()
	defer v.mu.Unlock()
	switch action {
	case "status":
	case "open":
		if v.window == nil {
			v.window, v.close = context.WithCancel(context.Background())
			v.revision++
		}
	case "close":
		if v.window != nil {
			v.close()
			v.window, v.close = nil, nil
			a.access.mu.Lock()
			for _, r := range a.access.collabs {
				if r.State != "ended" {
					a.access.changeCollaboration(r, "ended")
				}
			}
			a.access.mu.Unlock()
		}
	default:
		return ValveStatus{}, errors.New("expected valve status, open or close")
	}
	return ValveStatus{Scope: "host", Open: v.window != nil}, nil
}

type masterValveKey struct{}

// CaptureMasterValve binds the first observed admission window. Capturing a
// closed valve also fences a request arriving before a concurrent human open.
func (a *Application) CaptureMasterValve(ctx context.Context) context.Context {
	if manualClient(ctx) {
		return ctx
	}
	if _, ok := ctx.Value(masterValveKey{}).(valveCapture); ok {
		return ctx
	}
	a.masterValve.mu.Lock()
	a.access.mu.Lock()
	window := a.masterValve.window
	revision := a.access.valveRevision
	collabRevision := a.access.collabRevision
	a.access.mu.Unlock()
	a.masterValve.mu.Unlock()
	return context.WithValue(ctx, masterValveKey{}, valveCapture{window: window, channelRevision: revision, collabRevision: collabRevision})
}

type valveCapture struct {
	collabRevision  uint64
	window          context.Context
	channelRevision uint64
}

// GuardMasterValve ties device calls to their original window. HTTP workers
// that outlive the request inherit the veto through retained credential uses.
// Stdio observations have only the lifetime of the call.
func (a *Application) GuardMasterValve(ctx context.Context) (context.Context, func(), error) {
	if manualClient(ctx) {
		return ctx, func() {}, nil
	}
	ctx = a.CaptureMasterValve(ctx)
	window := ctx.Value(masterValveKey{}).(valveCapture).window
	if window == nil || window.Err() != nil {
		return nil, nil, ErrValveClosed
	}
	work, cancel := context.WithCancelCause(ctx)
	if parent := requestCredentialUse(ctx); parent != nil {
		use, err := parent.retainWindow(cancel, window)
		if err != nil {
			cancel(err)
			return nil, nil, err
		}
		work = context.WithValue(work, credentialUseKey{}, use)
		return work, func() { use.finish(); cancel(nil) }, nil
	}
	stop := context.AfterFunc(window, func() { cancel(ErrValveClosed) })
	return work, func() { stop(); cancel(nil) }, nil
}

func checkCapturedValve(ctx context.Context) error {
	if v, ok := ctx.Value(masterValveKey{}).(valveCapture); ok && (v.window == nil || v.window.Err() != nil) {
		return ErrValveClosed
	}
	return nil
}
