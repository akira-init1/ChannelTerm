package config

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// SSHLoginGrant authorizes login to one pinned account using Host-owned
// credential paths. The issuing administrator supplies these paths.
type SSHLoginGrant struct {
	Endpoint   string `json:"endpoint"`
	Port       int    `json:"port"`
	HostKey    string `json:"host_key"`
	ClientKey  string `json:"client_key"`
	PrivateKey string `json:"private_key"`
	KnownHosts string `json:"known_hosts"`
}

// Matches checks the independently approved target against the current catalog.
func (g SSHLoginGrant) Matches(c SavedChannel) bool {
	return c.Backend == "ssh" && (ChannelTarget{Endpoint: g.Endpoint, SSHPort: g.Port, SSHHostKey: g.HostKey}).MatchesTarget(c)
}

// Validate checks one complete delegation before publication or use.
func (g SSHLoginGrant) Validate(id string) error {
	c := SavedChannel{ID: id, Name: id, Backend: "ssh", Endpoint: g.Endpoint, SSHPort: g.Port, SSHHostKey: g.HostKey}
	if !filepath.IsAbs(g.PrivateKey) || !filepath.IsAbs(g.KnownHosts) || !validHostFingerprint(g.ClientKey) || g.HostKey == "" || c.validate() != nil {
		return errors.New("SSH login requires a saved Channel, pinned account and absolute Host key and trust paths")
	}
	return nil
}

// SSHLoginAuthority contains the continuity marker and independent login and
// business grants for one credential issuance.
// A separate file per issuance lets credential retirement invalidate every
// persistent grant before returning, including when the executor is offline.
// Restoring an older client registration alone cannot restore these grants.
type SSHLoginAuthority struct {
	Version      int                          `json:"version"`
	Epoch        string                       `json:"epoch,omitempty"`
	Grants       map[string]SSHLoginGrant     `json:"channels"`
	Business     map[string]SSHBusinessPolicy `json:"business,omitempty"`
	ReadRequests map[string]*SSHReadRequest   `json:"read_requests,omitempty"`
}

// SSHAuthorityDirectory resolves the protected grants directory so a trusted
// operator adapter can verify its deployment permissions before serving.
// Keep the authoritative file outside the restorable HTTP configuration.
// All processes administering this domain derive the same sibling directory,
// including offline credential rotation and access through a symlink.
func (s ClientStore) SSHAuthorityDirectory() (string, error) {
	dir, err := filepath.EvalSymlinks(filepath.Dir(s.Path))
	if err != nil {
		return "", err
	}
	if filepath.Dir(dir) == dir {
		return filepath.Join(dir, ".channelterm-ssh-authority"), nil
	}
	return filepath.Join(filepath.Dir(dir), "."+filepath.Base(dir)+"-ssh-authority"), nil
}

func (s ClientStore) delegationPath(tag string) (string, error) {
	dir, err := s.SSHAuthorityDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.Base(s.Path)+".login-"+tag+".json"), nil
}

// AgentIssuanceCurrent checks the protected successor recorded at retirement.
// An unchanged pre-existing issuance has no marker. One small file per retired
// identity is enough to fence all of its older credentials after a restore.
func (s ClientStore) AgentIssuanceCurrent(id, tag string) (bool, error) {
	if !ValidClientID(id) || !ValidCredentialGeneration(tag) {
		return false, ErrAgentNotFound
	}
	path, err := s.agentContinuityPath(id)
	if err != nil {
		return false, err
	}
	data, err := readBoundedAuthFile(path, 64)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if string(data) == "retired" {
		return false, nil
	}
	if !ValidCredentialGeneration(string(data)) {
		return false, errors.New("invalid protected Agent issuance")
	}
	return string(data) == tag, nil
}

func (s ClientStore) agentContinuityPath(id string) (string, error) {
	dir, err := s.SSHAuthorityDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.Base(s.Path)+".agent-"+id), nil
}

// The registry lock is held. Publish the narrower authentication boundary
// before replacing the ordinary registry or removing its old business grants.
func (s ClientStore) recordAgentSuccessor(id, digest string) error {
	if !ValidClientID(id) {
		return ErrAgentNotFound
	}
	path, err := s.agentContinuityPath(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	next := "retired"
	if digest != "" {
		next = credentialTagFromDigest(digest)
	}
	return writeFileAtomically(path, []byte(next), 0600)
}

func (s ClientStore) readDelegations(tag string) (SSHLoginAuthority, error) {
	path, err := s.delegationPath(tag)
	if err != nil {
		return SSHLoginAuthority{}, err
	}
	data, err := readBoundedAuthFile(path, maxCatalogBytes)
	if errors.Is(err, os.ErrNotExist) {
		return SSHLoginAuthority{Version: 1, Grants: make(map[string]SSHLoginGrant)}, nil
	}
	if err != nil {
		return SSHLoginAuthority{}, err
	}
	var file SSHLoginAuthority
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&file) != nil || d.Decode(new(any)) != io.EOF || file.Version != 1 || file.Grants == nil || len(file.Grants) > 512 || len(file.Business) > 512 || len(file.ReadRequests) > 256 {
		return SSHLoginAuthority{}, errors.New("invalid SSH login delegation file")
	}
	for id, grant := range file.Grants {
		if err := grant.Validate(id); err != nil {
			return SSHLoginAuthority{}, err
		}
	}
	for id, policy := range file.Business {
		if policy.ChannelID != id || policy.Generation != tag || policy.Grant == nil || policy.Validate() != nil {
			return SSHLoginAuthority{}, errors.New("invalid SSH business delegation")
		}
	}
	for id, r := range file.ReadRequests {
		if r == nil || id != r.ID || r.Generation != tag || !ValidClientID(r.AgentID) || r.Target.Backend != "ssh" || r.Target.SSHHostKey == "" || r.Target.validate() != nil || len(r.Events) == 0 || r.Version != len(r.Events) {
			return SSHLoginAuthority{}, errors.New("invalid SSH read request record")
		}
		// Earlier read-only receipts had one implicit operation and lifetime.
		if r.Operation == "" && r.Lifetime == "" {
			r.Operation, r.Lifetime = "terminal.read", "until_revoked"
		}
		if r.Operation != "terminal.read" || r.Lifetime != "until_revoked" {
			return SSHLoginAuthority{}, errors.New("unsupported SSH read request scope")
		}
	}
	return file, nil
}

func (s ClientStore) removeDelegations(tag string) error {
	path, err := s.delegationPath(tag)
	if err != nil {
		return err
	}
	err = os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(path))
}

func (f clientFile) agentGeneration(id string) string {
	for _, c := range f.Clients {
		if c.ID == id && c.AgentType != "" {
			return c.grantReference()
		}
	}
	return ""
}

// EnsureLoginEpoch returns a marker for the active credential issuance. Only
// an explicit administrative publication creates it. Retirement removes it
// alongside durable grants. The marker alone authorizes no Channel.
func (s ClientStore) EnsureLoginEpoch(ctx context.Context, agent, tag string) (string, error) {
	var epoch string
	err := s.updateLoginAuthority(ctx, agent, tag, func(file *SSHLoginAuthority) bool {
		if file.Epoch != "" {
			epoch = file.Epoch
			return false
		}
		epoch = rand.Text()
		file.Epoch = epoch
		return true
	})
	return epoch, err
}

// SetLoginDelegation replaces one durable login under the credential registry
// lock. expected binds the management request to the reviewed issuance. A nil
// grant withdraws this login. Grant changes never edit the credential itself.
func (s ClientStore) SetLoginDelegation(ctx context.Context, agent, expected, channel string, grant *SSHLoginGrant) error {
	if s.Path == "" || !ValidClientID(agent) || !ValidCredentialGeneration(expected) || !ValidChannelID(channel) {
		return errors.New("invalid SSH login delegation subject")
	}
	if grant != nil {
		if err := grant.Validate(channel); err != nil {
			return err
		}
	}
	return s.updateLoginAuthority(ctx, agent, expected, func(file *SSHLoginAuthority) bool {
		// A newly published login lifetime can invalidate the reviewed one
		// even when both modes rely only on in-memory login authority.
		invalidated := false
		for _, r := range file.ReadRequests {
			if r.Target.ID == channel && r.State == "pending" {
				r.Record("stale", "login_policy_changed", "host")
				invalidated = true
			}
		}
		if grant == nil {
			if _, ok := file.Grants[channel]; !ok {
				return invalidated
			}
			delete(file.Grants, channel)
		} else {
			file.Grants[channel] = *grant
		}
		return true
	})
}

func (s ClientStore) updateLoginAuthority(ctx context.Context, agent, expected string, change func(*SSHLoginAuthority) bool) error {
	return s.UpdateSSHAuthority(ctx, agent, expected, func(file *SSHLoginAuthority) (bool, error) {
		return change(file), nil
	})
}

// UpdateSSHAuthority commits a reviewed request and any change to its SSH
// delegation in one replacement. The callback runs under the issuance lock.
// Returning false leaves the snapshot on disk unchanged.
func (s ClientStore) UpdateSSHAuthority(ctx context.Context, agent, expected string, change func(*SSHLoginAuthority) (bool, error)) error {
	if s.Path == "" || !ValidClientID(agent) || !ValidCredentialGeneration(expected) {
		return ErrAgentNotFound
	}
	return withConfigLock(ctx, s.Path, 0700, func() error {
		registry, err := s.readLocked()
		if err != nil {
			return err
		}
		if registry.agentGeneration(agent) != expected {
			return ErrAgentNotFound
		}
		if ok, err := s.AgentIssuanceCurrent(agent, expected); err != nil || !ok {
			return errors.Join(ErrAgentNotFound, err)
		}
		file, err := s.readDelegations(expected)
		if err != nil {
			return err
		}
		changed, err := change(&file)
		if err != nil || !changed {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(file.Grants) == 0 && len(file.Business) == 0 && file.Epoch == "" && len(file.ReadRequests) == 0 {
			return s.removeDelegations(expected)
		}
		data, err := json.Marshal(file)
		if err != nil {
			return err
		}
		if len(data) > maxCatalogBytes || len(file.Grants) > 512 || len(file.Business) > 512 {
			return errors.New("SSH delegation limit reached for this issuance")
		}
		path, err := s.delegationPath(expected)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		return writeFileAtomically(path, data, 0600)
	})
}

// LoginDelegations rechecks the exact Agent issuance and returns its detached
// snapshot in one transaction. Only the designated executor may use its durable grants.
func (s ClientStore) LoginDelegations(ctx context.Context, agent, tag string) (SSHLoginAuthority, error) {
	if s.Path == "" || !ValidClientID(agent) || !ValidCredentialGeneration(tag) {
		return SSHLoginAuthority{}, ErrAgentNotFound
	}
	snapshot, err := s.AgentGrantAuthority(ctx, agent, tag)
	return snapshot.Delegations, err
}

// AgentGrantSnapshot holds one verified issuance and its settings as observed
// under the registration lock. Its generation conveys no bearer authority.
type AgentGrantSnapshot struct {
	Revision     string
	Generation   string
	WriteAllowed bool
	Delegations  SSHLoginAuthority
}

// AgentGrantAuthority reads the current issuance for human inspection, or
// checks an explicit generation for an edit or an authenticated Agent request.
func (s ClientStore) AgentGrantAuthority(ctx context.Context, agent, expected string) (AgentGrantSnapshot, error) {
	var snapshot AgentGrantSnapshot
	if s.Path == "" || !ValidClientID(agent) || expected != "" && !ValidCredentialGeneration(expected) {
		return snapshot, ErrAgentNotFound
	}
	err := withConfigLock(ctx, s.Path, 0700, func() error {
		registry, err := s.readLocked()
		if err != nil {
			return err
		}
		for _, client := range registry.Clients {
			if client.ID != agent || client.AgentType == "" {
				continue
			}
			tag := client.grantReference()
			if tag == "" || expected != "" && expected != tag {
				return ErrAgentNotFound
			}
			if ok, err := s.AgentIssuanceCurrent(agent, tag); err != nil || !ok {
				return errors.Join(ErrAgentNotFound, err)
			}
			snapshot.Revision = (AgentPermission{AgentIdentity: client.agent(), WriteAllowed: client.WriteAllowed}).ReviewRevision(tag)
			snapshot.Generation, snapshot.WriteAllowed = tag, client.WriteAllowed
			snapshot.Delegations, err = s.readDelegations(tag)
			return err
		}
		return ErrAgentNotFound
	})
	return snapshot, err
}
