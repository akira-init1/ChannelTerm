package config

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"
)

// SSHReadRequest records the scope reviewed for a persistent terminal.read
// grant. Only the Business entry authorizes activation. The receipt and its
// event history are stored with that entry under the same issuance lock.
type SSHReadRequest struct {
	Activated    bool           `json:"activation_admitted,omitempty"`
	ID           string         `json:"request_id"`
	Version      int            `json:"version"`
	State        string         `json:"state"`
	Operation    string         `json:"operation"`
	Lifetime     string         `json:"lifetime"`
	AgentID      string         `json:"agent_id"`
	AgentName    string         `json:"agent_name"`
	Generation   string         `json:"credential_generation"`
	ExecutorID   string         `json:"executor_id"`
	HostInstance string         `json:"host_instance"`
	Target       SavedChannel   `json:"target"`
	Registration string         `json:"registration_generation"`
	LoginDigest  string         `json:"login_digest"`
	Created      time.Time      `json:"created_at"`
	Deadline     time.Time      `json:"pending_deadline"`
	Events       []SSHReadEvent `json:"events"`
}

// SSHReadEvent identifies a transition and the authenticated actor or Host
// that observed it. Actor IDs and issuance tags are public identifiers.
type SSHReadEvent struct {
	Action string    `json:"action"`
	Actor  string    `json:"actor"`
	At     time.Time `json:"at"`
}

// Record updates the version and the append-only history of this receipt.
func (r *SSHReadRequest) Record(state, event, actor string) {
	r.State = state
	r.Version++
	r.Events = append(r.Events, SSHReadEvent{event, actor, time.Now().UTC()})
}

// WithVisibleChannel serializes final authorization review with catalog edits.
// The callback may take the credential lock, following SetReviewedVisibility's
// catalog-before-registry order. It must not perform device operations.
func (s ChannelCatalog) WithVisibleChannel(ctx context.Context, agent, issuance, id string, review func(SavedChannel) error) error {
	return withConfigLock(ctx, s.Path, 0700, func() error {
		rows, err := s.VisibleTo(agent, issuance)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.ID == id {
				return review(row)
			}
		}
		return ErrRevisionConflict
	})
}

// Archive receipts before removing a retired issuance. Persist only reviewed
// targets and audit events. Login settings and grants never enter the archive.
func (s ClientStore) archiveReadRequests(tag string) error {
	f, err := s.readDelegations(tag)
	if err != nil {
		return err
	}
	if len(f.ReadRequests) == 0 {
		return nil
	}
	for _, r := range f.ReadRequests {
		if r.State == "pending" || r.State == "approved" {
			r.Record("stale", "credential_retired", "host")
		}
	}
	path, err := s.delegationPath(tag)
	if err != nil {
		return err
	}
	data, err := json.Marshal(f.ReadRequests)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path + ".audit"); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeFileAtomically(path+".audit", data, 0600)
}
