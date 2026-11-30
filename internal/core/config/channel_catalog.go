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

// DefaultChannelCatalog resolves the operator's selected Host directory
// without creating a Host identity, credential or file.
func DefaultChannelCatalog() (ChannelCatalog, error) {
	path, err := DefaultHTTPHostPath()
	if err != nil {
		return ChannelCatalog{}, err
	}
	return ChannelCatalog{Path: filepath.Join(filepath.Dir(path), "channels.json")}, nil
}

const maxCatalogBytes = 1 << 20

var (
	channelIDPattern   = regexp.MustCompile("^CH-[0-9a-f]{32}$")
	channelUserPattern = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$")
	channelHostLabel   = regexp.MustCompile("^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$")
)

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

func (c SavedChannel) validate() error {
	if !channelIDPattern.MatchString(c.ID) {
		return errors.New("invalid persistent Channel ID")
	}
	if !validClientName(c.Name) || strings.TrimSpace(c.Name) != c.Name {
		return errors.New("Channel name must be 1..128 bytes without controls or surrounding whitespace")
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
	Version    int             `json:"version"`
	Channels   []channelRecord `json:"channels"`
	originalV1 []byte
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
		return channelCatalogFile{Version: 2, Channels: []channelRecord{}}, nil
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
	if len(data) > maxCatalogBytes || !utf8.Valid(data) || d.Decode(&file) != nil || d.Decode(new(any)) != io.EOF || (file.Version != 1 && file.Version != 2) || file.Channels == nil {
		return channelCatalogFile{}, errors.New("invalid or unsupported Channel catalog")
	}
	if err := validateChannels(file.Channels); err != nil {
		return channelCatalogFile{}, err
	}
	if file.Version == 1 {
		for _, c := range file.Channels {
			if c.SSHHostKey != "" {
				return channelCatalogFile{}, errors.New("version 1 Channel catalog cannot define SSH trust")
			}
		}
		file.originalV1 = data
	}
	return file, nil
}

func validateChannels(channels []channelRecord) error {
	if len(channels) > 512 {
		return errors.New("Channel catalog limit exceeded")
	}
	names, ids := map[string]bool{}, map[string]bool{}
	for _, c := range channels {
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
	return nil
}

func (s ChannelCatalog) update(ctx context.Context, change func([]channelRecord) ([]channelRecord, error)) error {
	return withConfigLock(ctx, s.Path, 0o700, func() error {
		current, err := s.read()
		if err != nil {
			return err
		}
		next, err := change(current.Channels)
		if err != nil {
			return err
		}
		if err := validateChannels(next); err != nil {
			return err
		}
		data, err := json.MarshalIndent(channelCatalogFile{Version: 2, Channels: next}, "", "  ")
		if err != nil {
			return err
		}
		if len(data)+1 > maxCatalogBytes {
			return errors.New("Channel catalog size limit exceeded")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if current.originalV1 != nil {
			if err := s.preserveV1(current.originalV1); err != nil {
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
func (s ChannelCatalog) preserveV1(original []byte) error {
	path := s.Path + ".v1.bak"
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

// Create allocates a new identity even if an operator reuses a deleted name.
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
	if err := s.update(ctx, func(all []channelRecord) ([]channelRecord, error) {
		return append(all, channelRecord{SavedChannel: c}), nil
	}); err != nil {
		return SavedChannel{}, err
	}
	return c, nil
}

// Rename changes only the nickname of the exact resource ID. Its target and
// identity survive the rename. A stale ID cannot affect a replacement.
func (s ChannelCatalog) Rename(ctx context.Context, id, name string) error {
	return s.update(ctx, func(all []channelRecord) ([]channelRecord, error) {
		i, err := channelIndex(all, id)
		if err != nil {
			return nil, err
		}
		all[i].Name = name
		return all, nil
	})
}

// Remove deletes a saved definition by ID without changing any live Session.
func (s ChannelCatalog) Remove(ctx context.Context, id string) error {
	return s.update(ctx, func(all []channelRecord) ([]channelRecord, error) {
		i, err := channelIndex(all, id)
		if err != nil {
			return nil, err
		}
		return slices.Delete(all, i, i+1), nil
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
	return s.update(ctx, func(all []channelRecord) ([]channelRecord, error) {
		i, err := channelIndex(all, id)
		if err != nil {
			return nil, err
		}
		c := &all[i]
		if c.Backend != "ssh" {
			return nil, errors.New("only SSH Channels have a host key")
		}
		if c.SSHHostKey != "" && c.SSHHostKey != fingerprint {
			return nil, errors.New("a changed SSH host key requires a new saved Channel")
		}
		c.SSHHostKey = fingerprint
		return all, nil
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

// CredentialGenerationTag binds a verified bearer to its issuance for resource
// grants and task ownership. The tag cannot authenticate HTTP requests.
func CredentialGenerationTag(token string) string {
	digest := sha256.Sum256([]byte(token))
	return discoveryTag(hex.EncodeToString(digest[:]))
}
func discoveryTag(digest string) string {
	tag := sha256.Sum256([]byte("channelterm.channel.discover:" + digest))
	return hex.EncodeToString(tag[:])
}

// SetVisibility updates one resource grant while its catalog is locked. An
// inactive or rotated credential cannot inherit an earlier grant. Withdrawal
// also works after removal of the Agent registration.
func (s ChannelCatalog) SetVisibility(ctx context.Context, store ClientStore, id, agentID string, visible bool) error {
	return s.update(ctx, func(all []channelRecord) ([]channelRecord, error) {
		i, err := channelIndex(all, id)
		if err != nil {
			return nil, err
		}
		if !visible {
			delete(all[i].Readers, agentID)
			return all, nil
		}
		file, err := store.read()
		if err != nil {
			return nil, err
		}
		for _, c := range file.Clients {
			if c.ID == agentID && c.AgentType != "" && c.Digest != "" {
				if all[i].Readers == nil {
					all[i].Readers = make(map[string]string)
				}
				all[i].Readers[c.ID] = discoveryTag(c.Digest)
				return all, nil
			}
		}
		return nil, ErrAgentNotFound
	})
}
