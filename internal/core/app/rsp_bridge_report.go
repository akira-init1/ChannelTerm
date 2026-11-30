package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// BridgeReportRequest is a caller-selected account of external GDB activity.
// Kind is command, result, or state; Text must omit protocol bytes and secrets.
// Sequence increases per bridge; gaps are allowed so failed reporting cannot
// hold up debugging. This is not an execution request or a complete GDB audit.
type BridgeReportRequest struct {
	BridgeID string `json:"bridge_id"`
	Owner    string `json:"owner"`
	Sequence uint64 `json:"sequence"`
	Kind     string `json:"kind"`
	Text     string `json:"text"`
}

// BridgeReportResult acknowledges event publication, not GDB command execution.
type BridgeReportResult struct {
	BridgeID string `json:"bridge_id"`
	Sequence uint64 `json:"sequence"`
}

// ReportRSPBridge publishes Codex-reported text through the Session event stream.
// It never writes target bytes, runs GDB, changes target state, or renews leases.
// Failure/cancellation affects only reporting. The latest identical report may
// be retried by the current authorized writer without duplication.
// Only bounded UTF-8 text is accepted, with known bridge capabilities rejected.
// Callers remain responsible for omitting other secrets and raw RSP traffic.
func (a *Application) ReportRSPBridge(ctx context.Context, q BridgeReportRequest) (BridgeReportResult, error) {
	r, err := a.ownedBridge(ctx, q.BridgeID, q.Owner, ClientWrite)
	if err != nil {
		return BridgeReportResult{}, err
	}
	ctx, finish, err := a.guardConnection(ctx, r.connection)
	if err != nil {
		return BridgeReportResult{}, err
	}
	defer finish()
	if !a.matchesRequestRegistration(ctx, r.reference) {
		return BridgeReportResult{}, ErrSessionNotFound
	}
	if !localOperator(ctx) {
		ctx = ExternalControl(ctx)
	}
	if q.Kind != "command" && q.Kind != "result" && q.Kind != "state" {
		return BridgeReportResult{}, errors.New("report kind must be command, result, or state")
	}
	if q.Sequence == 0 || q.Sequence > 1<<53-1 || len(q.Text) > 4096 || strings.TrimSpace(q.Text) == "" || !utf8.ValidString(q.Text) {
		return BridgeReportResult{}, errors.New("report requires sequence 1..9007199254740991 and nonempty UTF-8 text of at most 4096 bytes")
	}
	for _, secret := range []string{r.request.Owner, r.owner, r.endpoint.Connection().Token} {
		if strings.Contains(q.Text, secret) {
			return BridgeReportResult{}, errors.New("report text contains a bridge capability; remove secrets before reporting")
		}
	}
	digest := sha256.Sum256([]byte(q.Kind + "\x00" + q.Text))
	r.op.Lock()
	defer r.op.Unlock()
	s := r.snapshot()
	if bridgeEnded(s.State) || s.State == "recovering" || !time.Now().Before(s.ExpiresAt) || r.terminal.State() != session.StateOpen {
		return BridgeReportResult{}, errors.New("bridge is not accepting reports; debugging and recovery are managed separately")
	}
	// Admit both publication and duplicate receipts after waiting for shutdown
	// or another report. Takeover and lease expiry fence the original writer.
	a.leases.mu.Lock()
	err = a.checkControlLocked(ctx, r.terminal, r.reference, "")
	if err == nil {
		lease, ok := a.leases.leases[r.terminal.ID()]
		if !ok || lease.sessionReference != r.reference || lease.Owner != r.owner || !time.Now().Before(lease.ExpiresAt) {
			err = ErrLeaseNotOwned
		}
	}
	a.leases.mu.Unlock()
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return BridgeReportResult{}, cause
		}
		return BridgeReportResult{}, err
	}
	a.observeAgentRegistration(ctx, r.terminal.ID(), r.reference)
	result := BridgeReportResult{BridgeID: r.id, Sequence: q.Sequence}
	if q.Sequence == r.reportSequence && digest == r.reportDigest {
		return result, nil
	}
	if q.Sequence <= r.reportSequence {
		return BridgeReportResult{}, errors.New("report sequence must increase; only the latest identical report may be retried")
	}
	r.terminal.PublishEvent(session.Event{
		Type: session.EventDebugClientReport, Actor: string(session.ActorAgent),
		Metadata: map[string]any{"bridge_id": r.id, "sequence": q.Sequence, "kind": q.Kind,
			"text": q.Text, "reported_by": "codex", "complete_audit": false},
	})
	r.reportSequence, r.reportDigest = q.Sequence, digest
	return result, nil
}
