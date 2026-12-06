package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// AgentIdentity is safe to return to a management client. Its ID is the
// authenticated client ID used by terminal operations across credential changes.
type AgentIdentity struct {
	ID        string `json:"agent_id"`
	Type      string `json:"agent_type"`
	Name      string `json:"display_name"`
	Status    string `json:"credential_status"`
	CreatedAt string `json:"created_at"`
}

// AgentPermission combines public credential status with its saved Host-wide grant.
type AgentPermission struct {
	AgentIdentity
	WriteAllowed bool   `json:"write_allowed"`
	Revision     string `json:"revision,omitempty"`
}

// UnmarshalJSON requires an explicit grant so that missing or null metadata
// cannot be presented to an operator as a verified read-only registration.
func (p *AgentPermission) UnmarshalJSON(data []byte) error {
	var row struct {
		AgentIdentity
		WriteAllowed *bool  `json:"write_allowed"`
		Revision     string `json:"revision"`
	}
	if err := json.Unmarshal(data, &row); err != nil {
		return err
	}
	if row.WriteAllowed == nil {
		return errors.New("missing Agent write_allowed grant")
	}
	if err := row.AgentIdentity.Validate(); err != nil {
		return err
	}
	*p = AgentPermission{AgentIdentity: row.AgentIdentity, WriteAllowed: *row.WriteAllowed, Revision: row.Revision}
	return nil
}

// AgentPermissions reads identities and grants from a single registration snapshot.
func (s ClientStore) AgentPermissions() ([]AgentPermission, error) {
	file, err := s.read()
	if err != nil {
		return nil, err
	}
	result := make([]AgentPermission, 0)
	for _, c := range file.Clients {
		if c.AgentType != "" {
			row, err := s.agentPermission(c)
			if err != nil {
				return nil, err
			}
			result = append(result, row)
		}
	}
	return result, nil
}

// The review token covers this identity only. The public generation changes
// on rotation even when status, nickname and admission remain identical.
func (s ClientStore) agentPermission(c clientCredential) (AgentPermission, error) {
	tag := c.grantReference()
	if tag != "" {
		ok, err := s.AgentIssuanceCurrent(c.ID, tag)
		if err != nil {
			return AgentPermission{}, err
		}
		if !ok {
			c.Digest = ""
		}
	}
	row := AgentPermission{AgentIdentity: c.agent(), WriteAllowed: c.WriteAllowed}
	row.Revision = row.ReviewRevision(tag)
	return row, nil
}

// ReviewRevision binds a reviewed identity and grant to a credential issuance.
// Agents start with write admission disabled. A caller recovering a failed initial
// delivery can derive the original revision without rereading a replacement.
func (row AgentPermission) ReviewRevision(issuance string) string {
	revision := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%t", row.ID, row.Name, issuance, row.Status, row.WriteAllowed)))
	return hex.EncodeToString(revision[:])
}

var productID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Validate checks public registration metadata before accepting it from a Host.
func (a AgentIdentity) Validate() error {
	id, err := hex.DecodeString(strings.TrimPrefix(a.ID, "CL-"))
	if err != nil || len(id) != 16 || !strings.HasPrefix(a.ID, "CL-") || !productID.MatchString(a.Type) ||
		(a.Status != "active" && a.Status != "revoked") || !validClientName(a.Name) {
		return errors.New("invalid agent registration metadata")
	}
	if _, err := time.Parse(time.RFC3339Nano, a.CreatedAt); err != nil {
		return errors.New("invalid agent creation date")
	}
	return nil
}

func validClientName(name string) bool {
	return name != "" && len(name) <= 128 && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl)
}

// managementCredentialPrefix is part of the secret covered by its stored digest.
const managementCredentialPrefix = "ctm_"

// IsManagementToken reports the issuance format used for client-side routing.
// Only Authenticate can verify the digest and authorize the registered kind.
func IsManagementToken(token string) bool {
	return strings.HasPrefix(token, managementCredentialPrefix)
}

func newCredential(kind string) (string, string, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", "", err
	}
	token := hex.EncodeToString(random[:])
	if kind == "user" {
		token = managementCredentialPrefix + token
	}
	digest := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(digest[:]), nil
}

func (c clientCredential) agent() AgentIdentity {
	status := "active"
	if c.Digest == "" {
		status = "revoked"
	}
	return AgentIdentity{ID: c.ID, Type: c.AgentType, Name: c.Name, Status: status, CreatedAt: c.CreatedAt}
}

// AddAgent issues one independent credential. Only the caller receives its
// plaintext, including when another identity uses the same product and name.
func (s ClientStore) AddAgent(product, name string) (AgentIdentity, string, error) {
	if !productID.MatchString(product) {
		return AgentIdentity{}, "", errors.New("invalid agent type: use 1..64 lowercase letters, digits, underscores or hyphens")
	}
	entry, token, err := s.register(name, "agent", product)
	if err != nil {
		return AgentIdentity{}, "", err
	}
	return entry.agent(), token, nil
}

// Agents lists public metadata for this Host's registered Agent identities.
func (s ClientStore) Agents() ([]AgentIdentity, error) {
	rows, err := s.AgentPermissions()
	if err != nil {
		return nil, err
	}
	agents := make([]AgentIdentity, len(rows))
	for i, row := range rows {
		agents[i] = row.AgentIdentity
	}
	return agents, nil
}

// ErrAgentNotFound indicates an unknown Agent ID, including IDs owned by
// management clients that cannot be modified through the Agent interface.
var ErrAgentNotFound = errors.New("agent identity not found")

func (s ClientStore) changeAgent(id string, change func(*clientCredential)) error {
	return s.update(func(file *clientFile) error {
		for i := range file.Clients {
			c := &file.Clients[i]
			if c.ID == id && c.AgentType != "" {
				change(c)
				return nil
			}
		}
		return ErrAgentNotFound
	})
}

// ValidateAgentDisplayName checks a proposed name using the registration's whitespace normalization.
func ValidateAgentDisplayName(name string) error {
	if !validClientName(strings.TrimSpace(name)) {
		return errors.New("invalid agent display name")
	}
	return nil
}

// RenameAgent changes display metadata without affecting access or attribution.
func (s ClientStore) RenameAgent(id, name string) error {
	name = strings.TrimSpace(name)
	if err := ValidateAgentDisplayName(name); err != nil {
		return err
	}
	return s.changeAgent(id, func(c *clientCredential) { c.Name = name })
}

// RotateAgent issues a replacement and returns the public generation retired
// by the same transaction. Rotation of a revoked identity retires no generation.
func (s ClientStore) RotateAgent(id string) (token, retired string, err error) {
	token, digest, err := newCredential("agent")
	if err != nil {
		return "", "", err
	}
	retired, err = s.replaceAgentDigest(id, digest)
	if err != nil {
		return "", "", err
	}
	return token, retired, nil
}

// RevokeAgent disables authentication and returns the generation actually
// retired. Repeating the action on a revoked identity returns an empty reference.
func (s ClientStore) RevokeAgent(id string) (string, error) {
	return s.replaceAgentDigest(id, "")
}

func (s ClientStore) replaceAgentDigest(id, digest string) (string, error) {
	var retired string
	err := s.changeAgent(id, func(c *clientCredential) {
		retired = c.grantReference()
		c.Digest = digest
	})
	if err != nil {
		return "", err
	}
	return retired, nil
}

// RemoveAgent deletes the registration and returns its last active generation,
// if any. A failed persistence operation returns no retirement confirmation.
func (s ClientStore) RemoveAgent(id string) (string, error) {
	var retired string
	err := s.update(func(file *clientFile) error {
		for i, c := range file.Clients {
			if c.ID == id && c.AgentType != "" {
				retired = c.grantReference()
				file.Clients = append(file.Clients[:i], file.Clients[i+1:]...)
				return nil
			}
		}
		return ErrAgentNotFound
	})
	if err != nil {
		return "", err
	}
	return retired, nil
}
