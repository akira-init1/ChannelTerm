package app

import (
	"context"
	"errors"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// CurrentChannelRequest identifies one reviewed open registration on the executing Host.
// Expected carries the complete catalog definition shown before binding or renaming.
type CurrentChannelRequest struct {
	Action     string               `json:"action"`
	SessionID  string               `json:"session_id"`
	Reference  string               `json:"reference"`
	Generation string               `json:"generation"`
	Expected   *config.SavedChannel `json:"expected,omitempty"`
	Name       string               `json:"name,omitempty"`
}

// CurrentChannelView records the authoritative binding and any durable creation.
// Created remains present if the new definition could not be bound.
type CurrentChannelView struct {
	Generation    string                `json:"generation"`
	Current       *config.SavedChannel  `json:"current,omitempty"`
	Channels      []config.SavedChannel `json:"channels,omitempty"`
	BindingFailed bool                  `json:"binding_failed,omitempty"`
	Created       *config.SavedChannel  `json:"created,omitempty"`
}

// ManageCurrentChannel reviews or changes one registration using the Host operator's
// catalog. Endpoint and protocol come exclusively from the open registration.
func (a *Application) ManageCurrentChannel(ctx context.Context, q CurrentChannelRequest) (CurrentChannelView, error) {
	var v CurrentChannelView
	if err := CheckHostManagement(ctx); err != nil {
		return v, err
	}
	if a.catalog.Path == "" || q.Generation == "" {
		return v, ErrChannelNotOwned
	}
	live, m, _ := a.manager.LookupRegistration(q.SessionID)
	if live == nil || live.ID() != q.SessionID || m.Reference != q.Reference {
		return v, ErrChannelNotOwned
	}
	gen, bound := a.manager.RegistrationIdentity(q.SessionID, q.Reference)
	if gen != q.Generation {
		return v, ErrChannelNotOwned
	}
	v.Generation = gen
	if bound != "" {
		saved, err := a.catalog.ByID(bound)
		if err != nil || a.verifyChannelTarget(saved, q.Reference) != nil {
			return v, ErrChannelNotOwned
		}
		v.Current = &saved
	}
	switch q.Action {
	case "inspect":
		return v, nil
	case "catalog", "candidates":
		rows, err := a.catalog.List()
		if err != nil {
			return v, err
		}
		for _, s := range rows {
			if q.Action == "catalog" || a.verifyChannelTarget(s, q.Reference) == nil {
				v.Channels = append(v.Channels, s)
			}
		}
		return v, nil
	case "rename":
		if q.Expected == nil || v.Current == nil || *v.Current != *q.Expected {
			return v, ErrChannelNotOwned
		}
		if err := a.catalog.RenameReviewed(ctx, *q.Expected, q.Name); err != nil {
			return v, err
		}
	case "bind":
		if v.Current != nil || q.Expected == nil {
			return v, ErrChannelNotOwned
		}
		if err := a.bindSavedChannel(ctx, q.Expected.ID, q.SessionID, q.Generation, q.Expected); err != nil {
			return v, err
		}
	case "create":
		if v.Current != nil || m.Transport != "serial" || q.Expected != nil || a.verifyChannelTarget(config.SavedChannel{Backend: m.Transport, Endpoint: m.Endpoint}, q.Reference) != nil {
			return v, ErrChannelNotOwned
		}
		saved, err := a.catalog.Create(ctx, q.Name, m.Transport, m.Endpoint, 0)
		if err != nil {
			return v, err
		}
		v.Created = &saved
		if err := a.bindSavedChannel(ctx, saved.ID, q.SessionID, q.Generation, &saved); err != nil {
			v.BindingFailed = true
			return v, nil
		}
	default:
		return v, errors.New("unknown current Channel action")
	}
	// Read back the actual registration. Preserve the durable creation receipt even
	// if a close raced the final observation.
	gen, bound = a.manager.RegistrationIdentity(q.SessionID, q.Reference)
	v.Current = nil
	if gen == q.Generation && bound != "" {
		saved, err := a.catalog.ByID(bound)
		if err == nil && a.verifyChannelTarget(saved, q.Reference) == nil {
			v.Current = &saved
		}
	}
	return v, nil
}
