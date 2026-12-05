package config

import (
	"context"
	"errors"
	"fmt"
)

// ProfileAliasRequest names an offline definition. Existing is an exact catalog
// selection, never a guess from an address. A rename requires the definition
// referenced by the profile. Linking conveys no live binding or authority.
type ProfileAliasRequest struct {
	Name     string
	Existing *SavedChannel
	Defaults UserDefaults
}

// SaveAlias creates or links a reviewed profile and Channel. The catalog is
// published first. On a later profile failure the returned Channel identifies
// the durable definition the operator can select when retrying.
func (s ProfileStore[T]) SaveAlias(ctx context.Context, catalog ChannelCatalog, revision string, profile T, q ProfileAliasRequest) (SavedChannel, error) {
	head := s.header(&profile)
	list, err := s.List()
	if err != nil {
		return SavedChannel{}, err
	}
	if list.Revision != revision {
		return SavedChannel{}, ErrRevisionConflict
	}
	if head.ID != "" {
		current, err := s.Select(list, head.ID, false)
		if err != nil {
			return SavedChannel{}, err
		}
		if s.header(&current).ID != head.ID {
			return SavedChannel{}, ErrProfileNotFound
		}
		profile = current
	}
	if head.ID == "" && head.ChannelID != "" {
		return SavedChannel{}, errors.New("new profile must select a Channel explicitly")
	}
	if head.ChannelID != "" {
		if q.Existing == nil || q.Existing.ID != head.ChannelID || q.Existing.Backend != s.protocol {
			return SavedChannel{}, errors.New("review the referenced Channel before renaming")
		}
		// Serialize the reference check with ordinary profile writers. Take the
		// profile lock before the catalog lock; neither operation opens a Session.
		err = withConfigLock(ctx, s.path, 0700, func() error {
			latest, err := s.List()
			if err != nil {
				return err
			}
			if latest.Revision != revision {
				return ErrRevisionConflict
			}
			return catalog.RenameReviewed(ctx, *q.Existing, q.Name)
		})
		if err != nil {
			return SavedChannel{}, err
		}
		return catalog.ByID(head.ChannelID)
	}
	creating := head.ID == ""
	if creating {
		if err := s.assignID(&profile); err != nil {
			return SavedChannel{}, err
		}
		// Reject invalid drafts before allocating a durable security identity.
		list.Connections = append(list.Connections, profile)
		if err := s.check(list); err != nil {
			return SavedChannel{}, err
		}
	}
	_, _, endpoint, port := ProfileAliasTarget(q.Defaults, profile)
	var selected SavedChannel
	if q.Existing == nil {
		selected, err = catalog.Create(ctx, q.Name, s.protocol, endpoint, port)
	} else {
		selected, err = catalog.ByID(q.Existing.ID)
		if err == nil && (selected != *q.Existing || selected.Backend != s.protocol || selected.Endpoint != endpoint || selected.SSHPort != port || selected.Name != q.Name) {
			return SavedChannel{}, fmt.Errorf("%w: review the selected Channel", ErrRevisionConflict)
		}
	}
	if err != nil {
		return SavedChannel{}, err
	}
	if creating {
		head.ChannelID = selected.ID
		_, err = s.edit(ctx, revision, func(latest *ProfileList[T]) error {
			latest.Connections = append(latest.Connections, profile)
			return nil
		})
	} else {
		_, err = s.Update(ctx, revision, head.ID, func(v *T) error { s.header(v).ChannelID = selected.ID; return nil })
	}
	if err != nil {
		return selected, fmt.Errorf("Channel %s exists; profile save was not confirmed. Refresh and review the profile and Channel before retrying: %w", selected.ID, err)
	}
	return selected, nil
}

// ProfileAliasTarget describes the configured locator independently of hardware identity or live binding.
func ProfileAliasTarget[T SerialConnection | SSHConnection](d UserDefaults, p T) (h ProfileHeader, backend, endpoint string, port int) {
	switch v := any(p).(type) {
	case SerialConnection:
		return v.ProfileHeader, "serial", v.Port, 0
	case SSHConnection:
		settings, _ := ResolveSSHSettings(d.SSH.Defaults.SSHSettings, v.SSHSettings, SSHSettings{})
		return v.ProfileHeader, "ssh", v.User + "@" + v.Host, *settings.Port
	}
	panic("unsupported profile")
}
