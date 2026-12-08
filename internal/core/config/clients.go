package config

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

// ClientIdentity is a public credential registration, not an OS user identity
// or a Session/Attachment identifier. Names are display data, never authority.
type ClientIdentity struct {
	ID   string `json:"client_id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// WriteAllowed is set by the Host administrator. It is not inferred
	// from a caller's actor label or possession of the legacy shared token.
	WriteAllowed bool `json:"write_allowed"`
}

type clientCredential struct {
	ClientIdentity
	AgentType string `json:"agent_type,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	Digest    string `json:"sha256,omitempty"`
}

type clientFile struct {
	Version int                `json:"version"`
	Clients []clientCredential `json:"clients"`
}

// ClientStore persists independent HTTP credentials for one Host authentication
// domain. Only token digests are retained. The embedding local account is trusted
// to edit this file; this is not isolation from processes running as that account.
type ClientStore struct {
	Path                     string
	reviewID, reviewRevision string
}

// WithAgentRevision requires the selected Agent snapshot to match inside the
// next registration transaction made through the returned store copy.
func (s ClientStore) WithAgentRevision(id, revision string) ClientStore {
	s.reviewID, s.reviewRevision = id, revision
	return s
}

// Register creates a named independent credential. The returned secret is shown
// only once; callers must deliver it privately. Registrations are bounded to 128.
func (s ClientStore) Register(name, kind string) (ClientIdentity, string, error) {
	product := ""
	if kind == "agent" {
		product = "private"
	}
	entry, token, err := s.register(name, kind, product)
	return entry.ClientIdentity, token, err
}

func (s ClientStore) register(name, kind, product string) (clientCredential, string, error) {
	name = strings.TrimSpace(name)
	if !validClientName(name) {
		return clientCredential{}, "", errors.New("client name must be 1..128 UTF-8 bytes without controls")
	}
	if kind != "user" && kind != "agent" {
		return clientCredential{}, "", errors.New("client kind must be user or agent")
	}
	token, digest, err := newCredential(kind)
	if err != nil {
		return clientCredential{}, "", err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return clientCredential{}, "", err
	}
	identity := ClientIdentity{ID: "CL-" + hex.EncodeToString(id[:]), Name: name, Kind: kind, WriteAllowed: kind == "user"}
	entry := clientCredential{ClientIdentity: identity, Digest: digest, AgentType: product}
	if product != "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	err = s.update(func(file *clientFile) error {
		if len(file.Clients) >= 128 {
			return errors.New("client registration limit reached; remove unused clients")
		}
		file.Clients = append(file.Clients, entry)
		return nil
	})
	if err != nil {
		return clientCredential{}, "", err
	}
	return entry, token, nil
}

// List returns only public registrations. Reading an unused store creates no
// files. A corrupt or oversized store fails closed without exposing its content.
func (s ClientStore) List() ([]ClientIdentity, error) {
	file, err := s.read()
	if err != nil {
		return nil, err
	}
	result := make([]ClientIdentity, 0, len(file.Clients))
	for _, client := range file.Clients {
		result = append(result, client.ClientIdentity)
	}
	return result, nil
}

// GrantReference returns a non-bearer reference to a registered credential's
// current issuance. Revoked credentials and retired Agent registrations have none.
func (s ClientStore) GrantReference(clientID string) (string, error) {
	file, err := s.read()
	if err != nil {
		return "", err
	}
	for _, c := range file.Clients {
		if c.ID == clientID {
			if ref := c.grantReference(); ref != "" {
				if c.AgentType != "" {
					if ok, err := s.AgentIssuanceCurrent(c.ID, ref); err != nil || !ok {
						return "", errors.Join(ErrAgentNotFound, err)
					}
				}
				return ref, nil
			}
			break
		}
	}
	return "", errors.New("active client credential not found")
}

func (c clientCredential) grantReference() string {
	if c.Digest == "" || c.Kind != "user" && c.AgentType == "" {
		return ""
	}
	return credentialTagFromDigest(c.Digest)
}

// GenerationActive checks all registrations before a Host enforces retirement.
// Store corruption or a malformed reference cannot establish retirement.
func (s ClientStore) GenerationActive(tag string) (bool, error) {
	if !ValidCredentialGeneration(tag) {
		return false, errors.New("invalid credential generation")
	}
	file, err := s.read()
	if err != nil {
		return false, err
	}
	for _, c := range file.Clients {
		if c.grantReference() == tag {
			if c.AgentType != "" {
				return s.AgentIssuanceCurrent(c.ID, tag)
			}
			return true, nil
		}
	}
	return false, nil
}

// CredentialGenerationTag binds a verified bearer to its issuance for resource
// grants and task ownership. The tag cannot authenticate HTTP requests.
func CredentialGenerationTag(token string) string {
	digest := sha256.Sum256([]byte(token))
	return credentialTagFromDigest(hex.EncodeToString(digest[:]))
}

// ValidCredentialGeneration checks the canonical encoding of a non-bearer grant reference.
func ValidCredentialGeneration(tag string) bool {
	raw, err := hex.DecodeString(tag)
	return err == nil && len(raw) == sha256.Size && tag == hex.EncodeToString(raw)
}

func credentialTagFromDigest(digest string) string {
	// This domain is part of the persisted Channel visibility grant format.
	tag := sha256.Sum256([]byte("channelterm.channel.discover:" + digest))
	return hex.EncodeToString(tag[:])
}

// Authenticate reads the current registrations on every request so removal takes
// effect without restarting a Host. Existing in-flight requests are not cancelled.
func (s ClientStore) Authenticate(token string) (ClientIdentity, bool, error) {
	file, err := s.read()
	if err != nil {
		return ClientIdentity{}, false, err
	}
	digest := sha256.Sum256([]byte(token))
	want := hex.EncodeToString(digest[:])
	for _, client := range file.Clients {
		if client.Digest != want {
			continue
		}
		// Older desktop versions could give a human's bearer to an Agent.
		// Reject that entire issuance generation even if its digest is on disk.
		if client.Kind == "user" && !IsManagementToken(token) ||
			client.Kind == "agent" && client.AgentType == "" {
			break
		}
		if client.AgentType != "" {
			if ok, err := s.AgentIssuanceCurrent(client.ID, client.grantReference()); err != nil || !ok {
				return ClientIdentity{}, false, err
			}
		}
		return client.ClientIdentity, true, nil
	}
	return ClientIdentity{}, false, nil
}

// Remove revokes a registration for subsequent requests. Unknown IDs fail rather
// than implying that an unrelated credential was revoked.
func (s ClientStore) Remove(id string) error {
	return s.update(func(file *clientFile) error {
		for i, client := range file.Clients {
			if client.ID == id {
				file.Clients = append(file.Clients[:i], file.Clients[i+1:]...)
				return nil
			}
		}
		return errors.New("client registration not found")
	})
}

// SetWriteAllowed changes an agent's permission for subsequent requests. It does
// not cancel work already accepted; operation cancellation is a separate use case.
func (s ClientStore) SetWriteAllowed(id string, allowed bool) error {
	return s.update(func(file *clientFile) error {
		for i := range file.Clients {
			if file.Clients[i].ID == id {
				if file.Clients[i].Kind != "agent" {
					return errors.New("write grants apply only to agent credentials")
				}
				file.Clients[i].WriteAllowed = allowed
				return nil
			}
		}
		return errors.New("client registration not found")
	})
}

// LocalClientTokenPath identifies the private credential used by trusted local
// clients of this Host domain. It is distinct from the legacy shared token.
func (s ClientStore) LocalClientTokenPath() string { return s.Path + ".local-token" }

// LoadOrCreateLocalClientToken bootstraps the local account's management client.
// Cross-process locking serializes creation. An existing revoked credential is
// never silently recreated; the user must deliberately remove its private file.
// Filesystem access is the trust boundary, not the name of the calling process.
func (s ClientStore) LoadOrCreateLocalClientToken() (string, error) {
	path := s.LocalClientTokenPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	lock := flock.New(path + ".lock")
	if err := lock.Lock(); err != nil {
		return "", err
	}
	defer lock.Unlock()
	data, err := os.ReadFile(path)
	if err == nil {
		token := strings.TrimSpace(string(data))
		client, ok, err := s.Authenticate(token)
		if err != nil {
			return "", err
		}
		if !ok || client.Kind != "user" {
			return "", errors.New("local management credential is invalid or revoked; explicitly remove its private file to register again")
		}
		return token, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	client, token, err := s.Register("Local CLI/Electron", "user")
	if err != nil {
		return "", err
	}
	if err := writeFileAtomically(path, []byte(token+"\n"), 0o600); err != nil {
		return "", errors.Join(err, s.Remove(client.ID))
	}
	return token, nil
}

func (s ClientStore) read() (clientFile, error) {
	// Reading an unused store must not create a directory or a lock file.
	if _, err := os.Stat(s.Path); errors.Is(err, os.ErrNotExist) {
		return clientFile{Version: 1}, nil
	} else if err != nil {
		return clientFile{}, fmt.Errorf("stat client registrations: %w", err)
	}
	// Windows cannot replace an open destination. All Hosts sharing the
	// store close their snapshot handles before a writer publishes a rotation.
	lock := flock.New(s.Path+".lock", flock.SetFlag(os.O_RDONLY|os.O_CREATE))
	if err := lock.RLock(); err != nil {
		return clientFile{}, fmt.Errorf("lock client registrations for reading: %w", err)
	}
	defer lock.Unlock()
	return s.readLocked()
}

// readLocked reads one snapshot under the caller's shared or exclusive lock.
func (s ClientStore) readLocked() (clientFile, error) {
	file := clientFile{Version: 1}
	f, err := os.Open(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return file, nil
	}
	if err != nil {
		return file, fmt.Errorf("open client registrations: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 128*1024+1))
	if err != nil {
		return file, fmt.Errorf("read client registrations: %w", err)
	}
	file = clientFile{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if len(data) > 128*1024 || decoder.Decode(&file) != nil || file.Version != 1 || len(file.Clients) > 128 || decoder.Decode(new(any)) != io.EOF {
		return clientFile{}, errors.New("invalid client registration file")
	}
	seenIDs, seenDigests := map[string]bool{}, map[string]bool{}
	for i := range file.Clients {
		client := &file.Clients[i]
		if client.Kind == "user" {
			client.WriteAllowed = true
		}
		digest, err := hex.DecodeString(client.Digest)
		id, idErr := hex.DecodeString(strings.TrimPrefix(client.ID, "CL-"))
		revoked := client.Kind == "agent" && client.AgentType != "" && client.Digest == ""
		if client.AgentType != "" {
			if client.Kind != "agent" || client.agent().Validate() != nil {
				return clientFile{}, errors.New("invalid agent registration metadata")
			}
		}
		if (!revoked && (err != nil || len(digest) != 32 || seenDigests[client.Digest])) || idErr != nil || len(id) != 16 || !strings.HasPrefix(client.ID, "CL-") || seenIDs[client.ID] ||
			(client.Kind != "user" && client.Kind != "agent") || !validClientName(client.Name) {
			return clientFile{}, errors.New("invalid client registration entry")
		}
		seenIDs[client.ID], seenDigests[client.Digest] = true, true
	}
	return file, nil
}

func (s ClientStore) update(change func(*clientFile) error) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	lock := flock.New(s.Path + ".lock")
	if err := lock.Lock(); err != nil {
		return fmt.Errorf("lock client registrations: %w", err)
	}
	defer lock.Unlock()
	file, err := s.readLocked()
	if err != nil {
		return err
	}
	if s.reviewRevision != "" {
		matched := false
		for _, c := range file.Clients {
			if c.AgentType == "" || c.ID != s.reviewID {
				continue
			}
			row, err := s.agentPermission(c)
			if err != nil {
				return err
			}
			matched = row.Revision == s.reviewRevision
			break
		}
		if !matched {
			return fmt.Errorf("%w: Agent registration changed; refresh and review the action", ErrRevisionConflict)
		}
	}
	previous := make(map[string]string)
	for _, c := range file.Clients {
		if c.AgentType != "" {
			previous[c.ID] = c.Digest
		}
	}
	if err := change(&file); err != nil {
		return err
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	if len(data)+1 > 128*1024 {
		return errors.New("client registration file size limit reached")
	}
	// Withdraw durable login before changing authentication. If publishing
	// the registry fails afterwards, the narrower login authority stays in force.
	current := make(map[string]string)
	for _, c := range file.Clients {
		if c.AgentType != "" {
			current[c.ID] = c.Digest
		}
	}
	for id, old := range previous {
		next := current[id]
		if next == old {
			continue
		}
		if err := s.recordAgentSuccessor(id, next); err != nil {
			return fmt.Errorf("publish Agent credential retirement: %w", err)
		}
		if old != "" {
			if err := s.archiveReadRequests(credentialTagFromDigest(old)); err != nil {
				return fmt.Errorf("archive retired SSH read requests: %w", err)
			}
			if err := s.removeDelegations(credentialTagFromDigest(old)); err != nil {
				return fmt.Errorf("retire SSH login delegations: %w", err)
			}
		}
	}
	return writeFileAtomically(s.Path, append(data, '\n'), 0o600)
}
