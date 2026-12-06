package config

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SavedChannel identifies an operator-defined terminal resource. The endpoint
// describes where to connect. It conveys neither peer identity nor authority.
// A serial endpoint names a native port. An SSH endpoint names USER@HOST.
type SavedChannel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Backend    string `json:"backend"`
	Endpoint   string `json:"endpoint"`
	SSHPort    int    `json:"ssh_port,omitempty"`
	SSHHostKey string `json:"ssh_host_key,omitempty"`
}

// ChannelCatalog owns the persistent resource definitions in one local Host
// directory. Its transactions never open transports or retain live Sessions.
type ChannelCatalog struct{ Path string }

// ChannelCatalogDirectoryEnv selects a local directory shared only for Channel
// definitions, discovery grants and execution locks.
const ChannelCatalogDirectoryEnv = "CHANNELTERM_CHANNEL_CATALOG_DIR"

// DefaultChannelCatalog resolves the catalog without creating files. An
// explicit catalog lets Hosts share definitions across authentication domains.
func DefaultChannelCatalog() (ChannelCatalog, error) {
	if dir := os.Getenv(ChannelCatalogDirectoryEnv); dir != "" {
		if !filepath.IsAbs(dir) {
			return ChannelCatalog{}, fmt.Errorf("%s must be an absolute directory", ChannelCatalogDirectoryEnv)
		}
		return ChannelCatalog{Path: filepath.Join(dir, "channels.json")}, nil
	}
	path, err := DefaultHTTPHostPath()
	if err != nil {
		return ChannelCatalog{}, err
	}
	return ChannelCatalog{Path: filepath.Join(filepath.Dir(path), "channels.json")}, nil
}

const (
	maxCatalogBytes = 1 << 20
	catalogVersion  = 3
)

var (
	channelIDPattern   = regexp.MustCompile("^CH-[0-9a-f]{32}$")
	channelUserPattern = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$")
	channelHostLabel   = regexp.MustCompile("^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$")
)

// ValidChannelID reports whether id is an immutable saved Channel identifier.
func ValidChannelID(id string) bool { return channelIDPattern.MatchString(id) }

func validChannelHost(host string) bool {
	if address, err := netip.ParseAddr(host); err == nil {
		// The SSH driver accepts unbracketed IP literals without a zone.
		return address.Zone() == ""
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if !channelHostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// ValidateChannelName checks the exact catalog name before an operator reviews a change.
func ValidateChannelName(name string) error {
	if !validClientName(name) || strings.TrimSpace(name) != name {
		return errors.New("Channel name must be 1..128 bytes without controls or surrounding whitespace")
	}
	return nil
}

func (c SavedChannel) validate() error {
	if !ValidChannelID(c.ID) {
		return errors.New("invalid persistent Channel ID")
	}
	if err := ValidateChannelName(c.Name); err != nil {
		return err
	}
	if c.Endpoint == "" || len(c.Endpoint) > 512 || !utf8.ValidString(c.Endpoint) || strings.ContainsFunc(c.Endpoint, unicode.IsControl) || strings.TrimSpace(c.Endpoint) != c.Endpoint {
		return errors.New("invalid Channel endpoint")
	}
	switch c.Backend {
	case "serial":
		if c.SSHPort != 0 || c.SSHHostKey != "" {
			return errors.New("serial Channels do not accept SSH settings")
		}
	case "ssh":
		user, host, ok := strings.Cut(c.Endpoint, "@")
		if !ok || !channelUserPattern.MatchString(user) || !validChannelHost(host) || c.SSHPort < 1 || c.SSHPort > 65535 {
			return errors.New("SSH Channels require USER@HOST and a port from 1 to 65535")
		}
		if c.SSHHostKey != "" && !validHostFingerprint(c.SSHHostKey) {
			return errors.New("invalid SHA256 SSH host key fingerprint")
		}
	default:
		return errors.New("Channel backend must be serial or ssh")
	}
	return nil
}

func validHostFingerprint(value string) bool {
	payload, ok := strings.CutPrefix(value, "SHA256:")
	if !ok {
		return false
	}
	digest, err := base64.RawStdEncoding.Strict().DecodeString(payload)
	return err == nil && len(digest) == sha256.Size && base64.RawStdEncoding.EncodeToString(digest) == payload
}

// A grant names the credential generation. Rotation invalidates the tag even
// if the operator retains the same Agent ID. Older binaries keep their
// original credential file format and cannot silently widen these grants.
type channelRecord struct {
	SavedChannel
	Readers map[string]string `json:"readers,omitempty"`
}

type channelCatalogFile struct {
	Version  int               `json:"version"`
	Channels []channelRecord   `json:"channels"`
	Retired  map[string]string `json:"retired_names,omitempty"` // exact nickname to last owning resource ID
	original []byte
}

// List returns a detached snapshot in creation order. A missing catalog is
// empty. Unsupported or malformed catalogs are never overwritten.
func (s ChannelCatalog) List() ([]SavedChannel, error) {
	return s.selectChannels("", "", true)
}

// VisibleTo returns a detached projection for a single authenticated credential.
func (s ChannelCatalog) VisibleTo(clientID, tag string) ([]SavedChannel, error) {
	if clientID == "" || tag == "" {
		return []SavedChannel{}, nil
	}
	return s.selectChannels(clientID, tag, false)
}

func (s ChannelCatalog) selectChannels(id, tag string, all bool) ([]SavedChannel, error) {
	file, err := s.read()
	if err != nil {
		return nil, err
	}
	out := make([]SavedChannel, 0, len(file.Channels))
	for _, row := range file.Channels {
		if all || row.Readers[id] == tag {
			out = append(out, row.SavedChannel)
		}
	}
	return out, nil
}

func (s ChannelCatalog) read() (channelCatalogFile, error) {
	f, err := os.Open(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return channelCatalogFile{Version: catalogVersion, Channels: []channelRecord{}}, nil
	}
	if err != nil {
		return channelCatalogFile{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCatalogBytes+1))
	if err != nil {
		return channelCatalogFile{}, err
	}
	var file channelCatalogFile
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if len(data) > maxCatalogBytes || !utf8.Valid(data) || d.Decode(&file) != nil || d.Decode(new(any)) != io.EOF || file.Version < 1 || file.Version > catalogVersion || file.Channels == nil {
		return channelCatalogFile{}, errors.New("invalid or unsupported Channel catalog")
	}
	if err := file.validate(); err != nil {
		return channelCatalogFile{}, err
	}
	if file.Version == 1 {
		for _, c := range file.Channels {
			if c.SSHHostKey != "" {
				return channelCatalogFile{}, errors.New("version 1 Channel catalog cannot define SSH trust")
			}
		}
	}
	if file.Version < catalogVersion {
		if file.Retired != nil {
			return channelCatalogFile{}, errors.New("retired Channel names require catalog version 3")
		}
		file.original = data
	}
	return file, nil
}

func (f channelCatalogFile) validate() error {
	if len(f.Channels) > 512 {
		return errors.New("Channel catalog limit exceeded")
	}
	names, ids := map[string]bool{}, map[string]bool{}
	for _, c := range f.Channels {
		if err := c.validate(); err != nil {
			return err
		}
		if len(c.Readers) > 128 {
			return errors.New("too many Channel discovery grants")
		}
		for id, tag := range c.Readers {
			rawID, err := hex.DecodeString(strings.TrimPrefix(id, "CL-"))
			rawTag, tagErr := hex.DecodeString(tag)
			if err != nil || len(rawID) != 16 || id != "CL-"+hex.EncodeToString(rawID) || tagErr != nil || len(rawTag) != sha256.Size {
				return errors.New("invalid Channel discovery grant")
			}
		}
		if names[c.Name] || ids[c.ID] {
			return errors.New("duplicate Channel name or ID")
		}
		names[c.Name], ids[c.ID] = true, true
	}
	for name, id := range f.Retired {
		if names[name] || !validClientName(name) || strings.TrimSpace(name) != name || !channelIDPattern.MatchString(id) {
			return errors.New("invalid retired Channel name or owner")
		}
	}
	return nil
}

func (s ChannelCatalog) update(ctx context.Context, change func(*channelCatalogFile) error) error {
	return withConfigLock(ctx, s.Path, 0o700, func() error {
		current, err := s.read()
		if err != nil {
			return err
		}
		if err := change(&current); err != nil {
			return err
		}
		if err := current.validate(); err != nil {
			return err
		}
		previousVersion := current.Version
		current.Version = catalogVersion
		data, err := json.MarshalIndent(current, "", "  ")
		if err != nil {
			return err
		}
		if len(data)+1 > maxCatalogBytes {
			return errors.New("Channel catalog size limit exceeded")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if current.original != nil {
			if err := s.preserveOriginal(previousVersion, current.original); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		return writeFileAtomically(s.Path, append(data, '\n'), 0o600)
	})
}

// Preserve the exact source bytes before the first operator edit upgrades the
// catalog. A conflicting backup blocks publication. All catalog writers hold
// the same lock. A backup is never used as runtime authority.
func (s ChannelCatalog) preserveOriginal(version int, original []byte) error {
	path := fmt.Sprintf("%s.v%d.bak", s.Path, version)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("Channel catalog backup must be a regular file")
		}
		backup, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		defer backup.Close()
		prior, err := io.ReadAll(io.LimitReader(backup, maxCatalogBytes+1))
		if err != nil || !bytes.Equal(original, prior) {
			return errors.New("existing Channel catalog backup differs; original catalog preserved")
		}
		// A previous process may have written all bytes without finishing
		// the durability barrier. Complete it before replacing the catalog.
		if err := backup.Sync(); err != nil {
			return err
		}
		return syncDirectory(filepath.Dir(path))
	}
	if err != nil {
		return err
	}
	_, err = f.Write(original)
	err = errors.Join(err, f.Sync(), f.Close())
	if err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return syncDirectory(filepath.Dir(path))
}

// Create allocates a new identity under a previously unused nickname.
// The default SSH port is 22. No credentials are accepted or generated.
func (s ChannelCatalog) Create(ctx context.Context, name, backend, endpoint string, port int) (SavedChannel, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return SavedChannel{}, err
	}
	if backend == "ssh" && port == 0 {
		port = 22
	}
	c := SavedChannel{ID: "CH-" + hex.EncodeToString(random[:]), Name: name, Backend: backend, Endpoint: endpoint, SSHPort: port}
	if err := s.update(ctx, func(f *channelCatalogFile) error {
		if err := f.claimName(name, c.ID, ""); err != nil {
			return err
		}
		f.Channels = append(f.Channels, channelRecord{SavedChannel: c})
		return nil
	}); err != nil {
		return SavedChannel{}, err
	}
	return c, nil
}

// Rename changes the nickname of the exact resource ID. Reassigning another
// resource's retired name requires an explicit, matching previous owner ID.
func (s ChannelCatalog) Rename(ctx context.Context, id, name, previousOwner string) error {
	return s.rename(ctx, id, name, previousOwner, nil)
}

// RenameReviewed checks the operator's displayed definition inside the catalog
// write transaction. A changed name, target or SSH pin requires a fresh review.
func (s ChannelCatalog) RenameReviewed(ctx context.Context, expected SavedChannel, name string) error {
	return s.rename(ctx, expected.ID, name, "", &expected)
}

func (s ChannelCatalog) rename(ctx context.Context, id string, name, previousOwner string, expected *SavedChannel) error {
	return s.update(ctx, func(f *channelCatalogFile) error {
		i, err := channelIndex(f.Channels, id)
		if err != nil {
			return err
		}
		if expected != nil && f.Channels[i].SavedChannel != *expected {
			return fmt.Errorf("%w: Channel definition changed; refresh and review the target", ErrRevisionConflict)
		}
		if err := f.claimName(name, id, previousOwner); err != nil {
			return err
		}
		c := &f.Channels[i]
		if c.Name != name {
			f.retire(c.Name, id)
			c.Name = name
		}
		return nil
	})
}

func (f *channelCatalogFile) claimName(name, id, previousOwner string) error {
	last := f.Retired[name]
	if previousOwner != "" && last != previousOwner {
		return errors.New("previous owner does not match the retired Channel name")
	}
	if last != "" && last != id && previousOwner != last {
		return fmt.Errorf("Channel name %q was retired by %s; rename an existing Channel with the confirmed previous owner", name, last)
	}
	delete(f.Retired, name)
	return nil
}

func (f *channelCatalogFile) retire(name, id string) {
	if f.Retired == nil {
		f.Retired = make(map[string]string)
	}
	f.Retired[name] = id
}

// Remove deletes a saved definition by ID without changing any live Session.
func (s ChannelCatalog) Remove(ctx context.Context, id string) error {
	return s.remove(ctx, id, nil)
}

// RemoveReviewed checks the operator's displayed definition inside the catalog
// write transaction. A changed name, target or SSH pin requires a fresh review.
func (s ChannelCatalog) RemoveReviewed(ctx context.Context, expected SavedChannel) error {
	return s.remove(ctx, expected.ID, &expected)
}

func (s ChannelCatalog) remove(ctx context.Context, id string, expected *SavedChannel) error {
	return s.update(ctx, func(f *channelCatalogFile) error {
		i, err := channelIndex(f.Channels, id)
		if err != nil {
			return err
		}
		if expected != nil && f.Channels[i].SavedChannel != *expected {
			return fmt.Errorf("%w: Channel definition changed; refresh and review the target", ErrRevisionConflict)
		}
		f.retire(f.Channels[i].Name, id)
		f.Channels = slices.Delete(f.Channels, i, i+1)
		return nil
	})
}

// ByID looks up an exact saved definition without interpreting a nickname.
func (s ChannelCatalog) ByID(id string) (SavedChannel, error) {
	file, err := s.read()
	if err != nil {
		return SavedChannel{}, err
	}
	i, err := channelIndex(file.Channels, id)
	if err != nil {
		return SavedChannel{}, err
	}
	return file.Channels[i].SavedChannel, nil
}

// PinSSHHostKey records the operator's independently verified fingerprint.
// A different peer needs a new resource ID and independent authorization.
func (s ChannelCatalog) PinSSHHostKey(ctx context.Context, id, fingerprint string) error {
	if !validHostFingerprint(fingerprint) {
		return errors.New("expected an OpenSSH SHA256 host key fingerprint")
	}
	return s.update(ctx, func(f *channelCatalogFile) error {
		i, err := channelIndex(f.Channels, id)
		if err != nil {
			return err
		}
		c := &f.Channels[i]
		if c.Backend != "ssh" {
			return errors.New("only SSH Channels have a host key")
		}
		if c.SSHHostKey != "" && c.SSHHostKey != fingerprint {
			return errors.New("a changed SSH host key requires a new saved Channel")
		}
		c.SSHHostKey = fingerprint
		return nil
	})
}

func channelIndex(all []channelRecord, id string) (int, error) {
	for i, c := range all {
		if c.ID == id {
			return i, nil
		}
	}
	return -1, fmt.Errorf("persistent Channel ID %q not found", id)
}

// SetVisibility updates one resource grant while its catalog is locked. An
// inactive or rotated credential cannot inherit an earlier grant. Withdrawal
// also works after removal of the Agent registration.
func (s ChannelCatalog) SetVisibility(ctx context.Context, store ClientStore, id, agentID string, visible bool) error {
	return s.setVisibility(ctx, store, id, agentID, visible, nil, "", false)
}

// SetReviewedVisibility changes discovery only for the reviewed resource,
// original Agent issuance and observed grant state.
func (s ChannelCatalog) SetReviewedVisibility(ctx context.Context, store ClientStore, target SavedChannel, agentID, issuance string, previous, visible bool) error {
	if !ValidCredentialGeneration(issuance) {
		return ErrAgentNotFound
	}
	return s.setVisibility(ctx, store, target.ID, agentID, visible, &target, issuance, previous)
}

func (s ChannelCatalog) setVisibility(ctx context.Context, store ClientStore, id, agentID string, visible bool, target *SavedChannel, issuance string, previous bool) error {
	return s.update(ctx, func(f *channelCatalogFile) error {
		i, err := channelIndex(f.Channels, id)
		if err != nil {
			return err
		}
		record := &f.Channels[i]
		if target != nil {
			if record.SavedChannel != *target || (record.Readers[agentID] == issuance) != previous {
				return ErrRevisionConflict
			}
			if _, err := store.AgentGrantAuthority(ctx, agentID, issuance); err != nil {
				return err
			}
			// Another issuance can have a dormant entry in a shared catalog.
			// A reviewed no-op on this issuance must preserve that record.
			if previous == visible {
				return nil
			}
			if visible {
				if record.Readers == nil {
					record.Readers = make(map[string]string)
				}
				record.Readers[agentID] = issuance
			} else {
				delete(record.Readers, agentID)
			}
			return nil
		}
		if !visible {
			delete(record.Readers, agentID)
			return nil
		}
		file, err := store.read()
		if err != nil {
			return err
		}
		for _, c := range file.Clients {
			if c.ID == agentID && c.AgentType != "" && c.Digest != "" {
				if record.Readers == nil {
					record.Readers = make(map[string]string)
				}
				record.Readers[c.ID] = credentialTagFromDigest(c.Digest)
				return nil
			}
		}
		return ErrAgentNotFound
	})
}
