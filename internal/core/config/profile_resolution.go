package config

import (
	"context"
	"errors"
	"fmt"
)

// SerialSnapshot holds the exact profiles and global defaults consulted by one request.
type SerialSnapshot struct {
	Defaults UserDefaults
	Profiles ProfileList[SerialConnection]
}

// ReadSerialSnapshot loads the selected ordinary configuration without opening any devices.
func ReadSerialSnapshot(path string) (SerialSnapshot, error) {
	d, err := ReadDefaults(path)
	if err != nil {
		return SerialSnapshot{}, err
	}
	profiles, err := SerialStore(path).List()
	return SerialSnapshot{d, profiles}, err
}

// Select returns the named profile or CP-ID. An empty selector may select the default only when requested.
func (s ProfileStore[T]) Select(list ProfileList[T], selector string, useDefault bool) (T, error) {
	var zero T
	if selector == "" && useDefault {
		selector = list.DefaultID
	}
	if selector == "" {
		return zero, nil
	}
	for _, p := range list.Connections {
		h := s.header(&p)
		if h.ID == selector || h.Name == selector {
			return p, nil
		}
	}
	return zero, fmt.Errorf("%w: %q", ErrProfileNotFound, selector)
}

// Resolve combines the selected profile and explicit request without inheriting a default profile for an explicit port.
func (s SerialSnapshot) Resolve(selector string, overrides SerialOverrides) (SerialProfile, error) {
	p, _, err := s.ResolveConnection(selector, overrides)
	if err != nil {
		return SerialProfile{}, err
	}
	return p.EffectiveProfile(), nil
}

// EffectiveProfile returns the wire parameters of a fully resolved serial connection.
func (p SerialConnection) EffectiveProfile() SerialProfile {
	return SerialProfile{Port: p.Port, BaudRate: *p.BaudRate, DataBits: *p.DataBits, Parity: *p.Parity, StopBits: *p.StopBits, FlowControl: *p.FlowControl, Wake: *p.Wake}
}

// ResolveConnection returns effective fields, selected identity and origins without opening hardware.
func (s SerialSnapshot) ResolveConnection(selector string, overrides SerialOverrides) (SerialConnection, map[string]string, error) {
	p, err := SerialStore("").Select(s.Profiles, selector, overrides.Port == nil)
	if err != nil {
		return SerialConnection{}, nil, err
	}
	if overrides.Port != nil {
		if p.ID != "" && p.Port != *overrides.Port {
			return SerialConnection{}, nil, errors.New("explicit port conflicts with selected profile")
		}
		if !validProfileText(*overrides.Port) {
			return SerialConnection{}, nil, ErrSerialPortRequired
		}
		p.Port = *overrides.Port
	}
	request := SerialSettings{BaudRate: overrides.BaudRate, DataBits: overrides.DataBits, Parity: overrides.Parity, StopBits: overrides.StopBits, FlowControl: overrides.FlowControl, Wake: overrides.Wake}
	v, sources := ResolveSerialSettings(s.Defaults.Serial.Defaults, p.SerialSettings, request)
	if err := v.validate(); err != nil {
		return SerialConnection{}, nil, err
	}
	p.SerialSettings = v
	p.Backend = settingValue("backend", new("builtin"), nil, p.Backend, nil, sources)
	if overrides.Port != nil {
		sources["port"] = "request"
	} else if p.ID != "" {
		sources["port"] = "profile"
	}
	var displaySources map[string]string
	p.Display, displaySources = ResolveDisplaySettings(s.Defaults.Terminal, p.Display, DisplaySettings{})
	for key, source := range displaySources {
		sources["display."+key] = source
	}
	return p, sources, nil
}

// SaveSerialSelection persists confirmed serial parameters while preserving the existing profile ID and display settings.
func SaveSerialSelection(ctx context.Context, path string, snapshot ProfileList[SerialConnection], name string, p SerialProfile, replace bool) error {
	store := SerialStore(path)
	settings := SerialSettings{BaudRate: &p.BaudRate, DataBits: &p.DataBits, Parity: &p.Parity, StopBits: &p.StopBits, FlowControl: &p.FlowControl, Wake: &p.Wake}
	for _, entry := range snapshot.Connections {
		if entry.Name != name {
			continue
		}
		if !replace {
			return ErrProfileExists
		}
		_, err := store.Update(ctx, snapshot.Revision, entry.ID, func(entry *SerialConnection) error { entry.Port = p.Port; entry.SerialSettings = settings; return nil })
		return err
	}
	_, err := store.Create(ctx, snapshot.Revision, SerialConnection{ProfileHeader: ProfileHeader{Name: name}, Port: p.Port, SerialSettings: settings}, len(snapshot.Connections) == 0)
	return err
}

// ErrProfileExists indicates that replacing a named profile requires an explicit decision.
var ErrProfileExists = errors.New("serial profile already exists")

// ResolveSSHConnection selects an ordinary SSH profile and applies the request for the next login.
// A direct destination bypasses the default profile. ChannelID remains an unverified hint.
func ResolveSSHConnection(path, selector, user, host string, request SSHSettings) (SSHConnection, DisplaySettings, map[string]string, error) {
	var profile SSHConnection
	defaults, err := ReadDefaults(path)
	if err != nil {
		return profile, DisplaySettings{}, nil, err
	}
	if selector != "" || host == "" {
		store := SSHStore(path)
		list, err := store.List()
		if err != nil {
			return profile, DisplaySettings{}, nil, err
		}
		profile, err = store.Select(list, selector, host == "")
		if err != nil {
			return profile, DisplaySettings{}, nil, err
		}
	}
	return ResolveSSHSelection(defaults, profile, user, host, request)
}

// ResolveSSHSelection computes login settings from an already selected snapshot.
// Callers can open exactly the destination displayed to the operator without a
// second profile lookup. A Channel ID on the profile confers no device access.
func ResolveSSHSelection(defaults UserDefaults, profile SSHConnection, user, host string, request SSHSettings) (SSHConnection, DisplaySettings, map[string]string, error) {
	if host != "" {
		if profile.ID != "" && (profile.Host != host || profile.User != user) {
			return profile, DisplaySettings{}, nil, errors.New("explicit SSH destination conflicts with selected profile")
		}
		profile.User, profile.Host = user, host
	}
	if profile.Host == "" {
		return profile, DisplaySettings{}, nil, errors.New("ssh requires exactly one USER@HOST destination or a profile")
	}
	effective, sources := ResolveSSHSettings(defaults.SSH.Defaults.SSHSettings, profile.SSHSettings, request)
	profile.SSHSettings = effective
	err := validateSSHConnection(profile)
	// These two rendering modes belong to serial clients. SSH profiles can
	// affirm UTF-8/text explicitly, but cannot enable a serial-only mode.
	displayDefaults := defaults.Terminal
	if displayDefaults.Encoding != nil && *displayDefaults.Encoding != "utf-8" {
		displayDefaults.Encoding = nil
	}
	if displayDefaults.View != nil && *displayDefaults.View != "text" {
		displayDefaults.View = nil
	}
	display, displaySources := ResolveDisplaySettings(displayDefaults, profile.Display, DisplaySettings{})
	for key, source := range displaySources {
		sources["display."+key] = source
	}
	if host != "" {
		sources["host"], sources["user"] = "request", "request"
	} else {
		sources["host"], sources["user"] = "profile", "profile"
	}
	profile.Backend = settingValue("backend", new("builtin"), defaults.SSH.Defaults.Backend, profile.Backend, nil, sources)
	return profile, display, sources, err
}
