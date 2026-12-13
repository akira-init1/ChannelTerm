package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// DefaultSSHIdentity is the default managed private-key filename on all platforms.
const DefaultSSHIdentity = "ChannelTerm_ed25519"

// SSH holds optional per-destination identity names, never private key material.
type SSH struct {
	Bindings map[string]string `toml:"bindings,omitempty"`
}

// IdentityName returns the key name for the next login and whether this exact
// endpoint has a binding. It does not read a key file.
func (s SSH) IdentityName(endpoint string) (name string, bound bool) {
	if name, bound := s.Bindings[endpoint]; bound {
		return name, true
	}
	return DefaultSSHIdentity, false
}

var sshIdentityName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// ValidSSHIdentityName reports whether name denotes a managed filename.
func ValidSSHIdentityName(name string) bool {
	return sshIdentityName.MatchString(name) && filepath.IsLocal(name)
}

// MissingSSHIdentity identifies a configured key by managed name without exposing its path.
type MissingSSHIdentity struct{ Name string }

// Error describes the missing managed identity.
func (e *MissingSSHIdentity) Error() string {
	return fmt.Sprintf("managed SSH identity %q is missing", e.Name)
}

// Unwrap lets callers recognize a missing file.
func (e *MissingSSHIdentity) Unwrap() error { return os.ErrNotExist }

// SSHIdentityPath resolves a single portable identity name under the user data directory.
func SSHIdentityPath(name string) (string, error) {
	if !ValidSSHIdentityName(name) {
		return "", errors.New("SSH identity name must be a local name of 1–64 letters, digits, underscores or hyphens")
	}
	path, err := DefaultPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "ssh", "identities", name), nil
}

// SelectedSSHIdentity resolves a binding or the default. A missing default is
// allowed for interactive password login; a broken binding must be reported.
func SelectedSSHIdentity(endpoint string) (string, error) {
	cfgPath, err := DefaultPath()
	if err != nil {
		return "", err
	}
	file, err := Load(cfgPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	name, bound := file.SSH.IdentityName(endpoint)
	path, err := SSHIdentityPath(name)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if bound {
			return "", &MissingSSHIdentity{Name: name}
		}
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("resolve managed SSH identity %q: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("managed SSH identity %q is not a regular file", name)
	}
	return path, nil
}

// BindSSHIdentity persists one exact destination's key selection under the
// same transaction lock as serial profiles. Existing connections stay open.
func BindSSHIdentity(endpoint, name string) error {
	path, err := SSHIdentityPath(name)
	if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("open managed SSH identity %q: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("managed SSH identity %q is not a regular file", name)
	}
	cfg, err := DefaultPath()
	if err != nil {
		return err
	}
	return Update(cfg, func(file *File) error {
		if file.SSH.Bindings == nil {
			file.SSH.Bindings = make(map[string]string)
		}
		file.SSH.Bindings[endpoint] = name
		return nil
	})
}
