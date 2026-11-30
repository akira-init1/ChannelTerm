package app

import (
	"context"
	"fmt"
	"net/netip"
	"sort"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// BridgeSummary is a non-secret snapshot of an unfinished external RSP bridge.
// Address and Port identify the Host endpoint, not an unauthenticated GDB target.
// SessionRef and Target are empty if the Session was removed during finalization.
// No management capability or connection descriptor is included.
type BridgeSummary struct {
	BridgeID      string    `json:"bridge_id"`
	SessionID     string    `json:"session_id"`
	SessionRef    string    `json:"session_ref"`
	Target        string    `json:"target"`
	Address       string    `json:"address"`
	Port          uint16    `json:"port"`
	State         string    `json:"state"`
	ExpiresAt     time.Time `json:"expires_at"`
	AutoKeepalive bool      `json:"auto_keepalive"`
}

// ListRSPBridges returns all unfinished external bridges in this Application,
// ordered by port, address, then bridge ID. Disconnected and recovering bridges
// remain included until finalization; closed, failed, and restored runs are
// excluded. Snapshots may change immediately after reading; this is not an
// OS-wide port scan. It neither renews leases nor sends target bytes.
// Observation requires Host read access and never consumes a bridge owner capability.
func (a *Application) ListRSPBridges(ctx context.Context) ([]BridgeSummary, error) {
	if err := a.checkHostInventoryRead(ctx); err != nil {
		return nil, err
	}
	bridges, err := a.debugBridgeInventory(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]BridgeSummary, 0, len(bridges))
	for _, bridge := range bridges {
		items = append(items, bridge.summary)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Port != items[j].Port {
			return items[i].Port < items[j].Port
		}
		if items[i].Address != items[j].Address {
			return items[i].Address < items[j].Address
		}
		return items[i].BridgeID < items[j].BridgeID
	})
	return items, ctx.Err()
}

type observedBridge struct {
	summary BridgeSummary
	updated time.Time
	client  session.ClientIdentity
}

// debugBridgeInventory supplies both Host-wide debugger views. Select Session
// metadata by the bridge's original registration even while it is finalizing.
func (a *Application) debugBridgeInventory(ctx context.Context) ([]observedBridge, error) {
	// Copy run pointers before reading per-run status so inventory collection
	// does not hold the coordinator lock across Session inspection or sorting.
	a.bridges.mu.Lock()
	runs := make([]*bridgeRun, 0, len(a.bridges.runs))
	for _, r := range a.bridges.runs {
		runs = append(runs, r)
	}
	a.bridges.mu.Unlock()
	items := make([]observedBridge, 0, len(runs))
	for _, r := range runs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r.mu.Lock()
		s, updated, client := r.status, r.updated, r.clientIdentity
		r.mu.Unlock()
		if bridgeEnded(s.State) {
			continue
		}
		address, err := netip.ParseAddrPort(s.Address)
		if err != nil {
			return nil, fmt.Errorf("read bridge address: %w", err)
		}
		_, info, _ := a.manager.LookupRegistration(r.reference)
		summary := BridgeSummary{
			BridgeID: s.BridgeID, SessionID: s.SessionID, SessionRef: info.Reference,
			Target: info.Endpoint, Address: s.Address, Port: address.Port(),
			State: s.State, ExpiresAt: s.ExpiresAt, AutoKeepalive: s.AutoKeepalive,
		}
		items = append(items, observedBridge{summary: summary, updated: updated, client: client})
	}
	return items, ctx.Err()
}
