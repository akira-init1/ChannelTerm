package config

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
)

// InvalidEditError reports a rejected candidate before any configuration write.
// Adapters may let the operator correct the input against the same revision.
type InvalidEditError struct{ Err error }

// Error preserves the validation diagnostic.
func (e *InvalidEditError) Error() string { return e.Err.Error() }

// Unwrap exposes the underlying validator error.
func (e *InvalidEditError) Unwrap() error { return e.Err }

// ErrRevisionConflict means a reviewed configuration has changed. Refresh before retrying.
var ErrRevisionConflict = errors.New("configuration changed; refresh before saving")

// ProfileHeader identifies an ordinary profile. ChannelID is an unverified reference.
type ProfileHeader struct {
	ID        string          `toml:"id" json:"id"`
	Name      string          `toml:"name" json:"name"`
	ChannelID string          `toml:"channel_id,omitempty" json:"channel_id,omitempty"`
	Backend   *string         `toml:"backend,omitempty" json:"backend,omitempty"`
	Display   DisplaySettings `toml:"display,omitempty" json:"display,omitempty"`
}

// SerialConnection holds only fields explicitly saved by the operator.
type SerialConnection struct {
	ProfileHeader
	Port string `toml:"port" json:"port"`
	SerialSettings
}

// SSHConnection describes an SSH login without credentials or runtime authority.
type SSHConnection struct {
	ProfileHeader
	User string `toml:"user" json:"user"`
	Host string `toml:"host" json:"host"`
	SSHSettings
}

// ProfileList is one protocol's ordered, revisioned snapshot.
type ProfileList[T SerialConnection | SSHConnection] struct {
	SchemaVersion int    `toml:"schema_version" json:"schema_version"`
	DefaultID     string `toml:"default_profile_id,omitempty" json:"default_profile_id,omitempty"`
	Connections   []T    `toml:"connections,omitempty" json:"connections"`
	Revision      string `toml:"-" json:"revision"`
}

// ProfileStore operates on a single protocol file beside the selected global configuration.
type ProfileStore[T SerialConnection | SSHConnection] struct {
	path, defaultsPath, protocol string
	header                       func(*T) *ProfileHeader
	validate                     func(T) error
}

// SerialStore selects the ordinary serial profiles for the given global configuration path.
func SerialStore(path string) ProfileStore[SerialConnection] {
	return ProfileStore[SerialConnection]{filepath.Join(filepath.Dir(path), "connections", "serial.toml"), path, "serial", func(p *SerialConnection) *ProfileHeader { return &p.ProfileHeader }, validateSerialConnection}
}

// SSHStore selects the ordinary SSH profiles for the given global configuration path.
func SSHStore(path string) ProfileStore[SSHConnection] {
	return ProfileStore[SSHConnection]{filepath.Join(filepath.Dir(path), "connections", "ssh.toml"), path, "ssh", func(p *SSHConnection) *ProfileHeader { return &p.ProfileHeader }, validateSSHConnection}
}

// CheckDefaultsRevision verifies the separate defaults file used to display
// inherited fields. Profile writes still compare their own revision under lock.
func (s ProfileStore[T]) CheckDefaultsRevision(expected string) error {
	d, err := ReadDefaults(s.defaultsPath)
	if err != nil {
		return err
	}
	if d.Revision != expected {
		return ErrRevisionConflict
	}
	return nil
}

// ValidateDraft checks filled fields without requiring an unfinished draft to
// have a name or endpoint. Saving still validates the complete protocol file.
func (s ProfileStore[T]) ValidateDraft(draft T) error {
	h := s.header(&draft)
	if h.Name != "" && !validProfileName(h.Name) {
		return errors.New("invalid profile name")
	}
	if err := validateDisplay(h.Display, s.protocol); err != nil {
		return err
	}
	switch p := any(draft).(type) {
	case SerialConnection:
		if p.Port != "" {
			return validateSerialConnection(p)
		}
		return p.SerialSettings.validate()
	case SSHConnection:
		return validateSSHFields(p, true)
	}
	return errors.New("unknown connection protocol")
}

func validProfileName(name string) bool {
	return validProfileText(name) && !strings.HasPrefix(name, "CP-") && len(name) <= 128
}

func configBytes(path string) ([]byte, string, error) {
	for _, target := range []string{filepath.Dir(path), path, path + ".lock"} {
		info, err := os.Lstat(target)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		if info.Mode()&os.ModeSymlink != 0 || target != filepath.Dir(path) && !info.Mode().IsRegular() {
			return nil, "", fmt.Errorf("unsafe configuration path %q", target)
		}
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "missing", nil
	}
	if err != nil {
		return nil, "", err
	}
	digest := sha256.Sum256(data)
	return data, hex.EncodeToString(digest[:]), nil
}

func decodeSettings(data []byte, path string, dest any) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("configuration %q requires UTF-8", path)
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(dest); err != nil {
		return fmt.Errorf("invalid TOML in %q: %w", path, err)
	}
	return nil
}

// List returns a fresh snapshot without creating files or performing device I/O.
func (s ProfileStore[T]) List() (ProfileList[T], error) {
	data, rev, err := configBytes(s.path)
	var list ProfileList[T]
	if err != nil {
		return list, err
	}
	if rev == "missing" {
		list.SchemaVersion = 1
	} else {
		if err := decodeSettings(data, s.path, &list); err != nil {
			return list, err
		}
		if err := s.check(list); err != nil {
			return list, fmt.Errorf("%s: %w", s.path, err)
		}
	}
	list.Revision = rev
	return list, nil
}

var profileIDSuffix = regexp.MustCompile("^[0-9a-f]{32}$")

func (s ProfileStore[T]) check(list ProfileList[T]) error {
	if list.SchemaVersion != 1 {
		return fmt.Errorf("unsupported profile schema_version %d (expected 1)", list.SchemaVersion)
	}
	ids, names := map[string]bool{}, map[string]bool{}
	for i, p := range list.Connections {
		h := s.header(&p)
		prefix := "CP-" + s.protocol + "-"
		if !strings.HasPrefix(h.ID, prefix) || !profileIDSuffix.MatchString(strings.TrimPrefix(h.ID, prefix)) || ids[h.ID] {
			return fmt.Errorf("connections[%d]: invalid or duplicate id", i)
		}
		if !validProfileName(h.Name) || names[h.Name] {
			return fmt.Errorf("connections[%d]: invalid or duplicate name", i)
		}
		if h.ChannelID != "" && !ValidChannelID(h.ChannelID) {
			return fmt.Errorf("connections[%d]: invalid channel_id", i)
		}
		if !allowedSetting(h.Backend, "builtin") {
			return fmt.Errorf("connections[%d]: unsupported backend", i)
		}
		if err := validateDisplay(h.Display, s.protocol); err != nil {
			return err
		}
		if err := s.validate(p); err != nil {
			return fmt.Errorf("connections[%d]: %w", i, err)
		}
		ids[h.ID], names[h.Name] = true, true
	}
	if list.DefaultID != "" && !ids[list.DefaultID] {
		return errors.New("default_profile_id references a missing profile")
	}
	return nil
}

func validProfileText(s string) bool {
	return s != "" && s == strings.TrimSpace(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (s ProfileStore[T]) edit(ctx context.Context, revision string, change func(*ProfileList[T]) error) (ProfileList[T], error) {
	var result ProfileList[T]
	if _, _, err := configBytes(s.path); err != nil {
		return result, err
	}
	err := withConfigLock(ctx, s.path, 0700, func() error {
		current, err := s.List()
		if err != nil {
			return err
		}
		if current.Revision != revision {
			return ErrRevisionConflict
		}
		if err := change(&current); err != nil {
			return err
		}
		if err := s.check(current); err != nil {
			return &InvalidEditError{Err: err}
		}
		data, err := toml.Marshal(current)
		if err != nil {
			return err
		}
		if err := replaceReviewed(ctx, s.path, data, revision); err != nil {
			return err
		}
		result, err = s.List()
		return err
	})
	return result, err
}

func replaceReviewed(ctx context.Context, path string, data []byte, revision string) error {
	if err := writeTemporaryAndPublish(path, data, 0600, func(temp, dest string) error {
		_, latest, err := configBytes(dest)
		if err != nil {
			return err
		}
		if latest != revision {
			return ErrRevisionConflict
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return replaceOrdinaryFile(temp, dest)
	}); err != nil {
		return err
	}
	stored, _, err := configBytes(path)
	if err != nil {
		return fmt.Errorf("configuration replaced; read-back failed: %w", err)
	}
	if !bytes.Equal(stored, data) {
		return fmt.Errorf("configuration replaced then modified: %w", ErrRevisionConflict)
	}
	return nil
}

// Create assigns a new immutable ID. makeDefault selects it in the same transaction.
func (s ProfileStore[T]) Create(ctx context.Context, revision string, draft T, makeDefault bool) (ProfileList[T], error) {
	return s.edit(ctx, revision, func(list *ProfileList[T]) error {
		if err := s.assignID(&draft); err != nil {
			return err
		}
		list.Connections = append(list.Connections, draft)
		if makeDefault {
			list.DefaultID = s.header(&draft).ID
		}
		return nil
	})
}

func (s ProfileStore[T]) assignID(draft *T) error {
	h := s.header(draft)
	if h.ID != "" {
		return errors.New("create requires an unassigned profile id")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	h.ID = "CP-" + s.protocol + "-" + hex.EncodeToString(id[:])
	return nil
}

func (s ProfileStore[T]) index(list ProfileList[T], id string) int {
	return slices.IndexFunc(list.Connections, func(p T) bool { return s.header(&p).ID == id })
}

// Update edits one exact profile against the caller's reviewed snapshot.
func (s ProfileStore[T]) Update(ctx context.Context, revision, id string, edit func(*T) error) (ProfileList[T], error) {
	return s.edit(ctx, revision, func(list *ProfileList[T]) error {
		i := s.index(*list, id)
		if i < 0 {
			return ErrProfileNotFound
		}
		if err := edit(&list.Connections[i]); err != nil {
			return err
		}
		if s.header(&list.Connections[i]).ID != id {
			return errors.New("profile id is immutable")
		}
		return nil
	})
}

// Delete removes one exact profile and clears its default reference atomically.
func (s ProfileStore[T]) Delete(ctx context.Context, revision, id string) (ProfileList[T], error) {
	return s.edit(ctx, revision, func(list *ProfileList[T]) error {
		i := s.index(*list, id)
		if i < 0 {
			return ErrProfileNotFound
		}
		list.Connections = slices.Delete(list.Connections, i, i+1)
		if list.DefaultID == id {
			list.DefaultID = ""
		}
		return nil
	})
}

// DeleteAll clears only this protocol's confirmed snapshot.
func (s ProfileStore[T]) DeleteAll(ctx context.Context, revision string) (ProfileList[T], error) {
	return s.edit(ctx, revision, func(list *ProfileList[T]) error { list.Connections = nil; list.DefaultID = ""; return nil })
}

// SetDefault selects a profile by ID or clears the reference with an empty ID.
func (s ProfileStore[T]) SetDefault(ctx context.Context, revision, id string) (ProfileList[T], error) {
	return s.edit(ctx, revision, func(list *ProfileList[T]) error { list.DefaultID = id; return nil })
}
