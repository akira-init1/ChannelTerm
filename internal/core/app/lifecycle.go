package app

import (
	"time"
)

// LifecycleEvent describes a Host decision using fixed codes, a generated Session
// reference and an optional public instance ID. No credential or device data belongs here.
type LifecycleEvent struct {
	Type          string
	Reason        string
	Reference     string
	InstanceID    string
	ExitTimeoutMS *int64
}

// expiredInstancesLocked releases observations at presence expiry. Accepted
// work keeps its own lifetime. Several expired instances can share one reference.
func (a *Application) expiredInstancesLocked(now time.Time) []LifecycleEvent {
	var events []LifecycleEvent
	refs := make(map[string]bool)
	for _, e := range a.instances.entries {
		if e.expiryReported || e.view.State == "ended" || now.Before(e.view.ExpiresAt) {
			continue
		}
		e.expiryReported = true
		e.stopObservations()
		if a.observe == nil {
			continue
		}
		instanceRefs := make(map[string]bool)
		for _, use := range e.uses {
			if use.reference != "" {
				instanceRefs[use.reference] = true
			}
			if !use.Active {
				refs[use.reference] = true
			}
		}
		if len(instanceRefs) == 0 {
			instanceRefs[""] = true
		}
		for ref := range instanceRefs {
			events = append(events, LifecycleEvent{Type: "instance_expired", Reason: "presence_ttl", InstanceID: e.view.ID, Reference: ref})
		}
	}
	return a.lastUsersLocked(events, refs, "instance_expired", now)
}

// lastUsersLocked counts explicit users, independently of transient calls, leases
// and workers, which can continue to protect a Session after its last user leaves.
func (a *Application) lastUsersLocked(events []LifecycleEvent, refs map[string]bool, reason string, now time.Time) []LifecycleEvent {
	if len(refs) == 0 {
		return events
	}
	for _, e := range a.instances.entries {
		if e.view.State == "ended" || !now.Before(e.view.ExpiresAt) {
			continue
		}
		for _, use := range e.uses {
			if !use.Active && use.observation.valid() {
				delete(refs, use.reference)
			}
		}
	}
	for ref := range refs {
		if ref != "" {
			events = append(events, LifecycleEvent{Type: "last_user_left", Reference: ref, Reason: reason})
		}
	}
	return events
}

func (a *Application) reportLifecycle(events []LifecycleEvent) {
	if a.observe == nil {
		return
	}
	for _, event := range events {
		a.observe(event)
	}
}

// unlockAndReport lets registry maintenance publish captured expiry before an
// expired record can be evicted, without performing I/O under the presence lock.
func (a *Application) unlockAndReport(events []LifecycleEvent) {
	a.instances.mu.Unlock()
	a.reportLifecycle(events)
}
