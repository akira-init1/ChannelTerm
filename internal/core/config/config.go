// Package config owns ChannelTerm's persisted connection configuration,
// connection policy, and user preferences.
//
// Configuration is intentionally separate from transports and Sessions. The
// application layer translates a resolved connection profile into the concrete
// transport configuration it needs; user preferences never take part in that
// translation.
package config

import (
	"encoding/hex"
	"errors"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/connectionpolicy"
)

// ManualConnection identifies one protected physical serial endpoint or SSH login on this Host.
type ManualConnection struct {
	Transport string `toml:"transport" json:"transport"`
	Endpoint  string `toml:"endpoint" json:"endpoint"`
}

// File is the complete ChannelTerm configuration file.
//
// Serial stores connection profiles, Connection stores discovery policy, and
// Preferences stores adapter-local user preferences. Host selects idle policy.
// FileTransfer grants
// managed transfers access to an explicit Host root and SSH profiles. They share one
// config.toml lifecycle, while their responsibilities remain independent.
//
// Empty preferences are omitted from TOML; client choices do not grant Host access.
type File struct {
	ManualOnly   []ManualConnection `toml:"manual_only,omitempty"`
	Host         Host               `toml:"host,omitempty"`
	Serial       Serial             `toml:"serial"`
	Connection   Connection         `toml:"connection"`
	Preferences  Preferences        `toml:"preferences,omitempty"`
	FileTransfer FileTransfer       `toml:"file_transfer,omitempty"`
	// TerminalAccess defines observation permissions keyed by saved Channel ID.
	TerminalAccess map[string]TerminalAccessRule `toml:"terminal_access,omitempty"`
}

// Host configures only persistent Host idleness. Empty values select the launch
// default; explicit "0s" disables that timeout for a newly launched Host.
type Host struct {
	IdleSessionTimeout string `toml:"idle_session_timeout,omitempty"`
	IdleExitTimeout    string `toml:"idle_exit_timeout,omitempty"`
}

// FileTransfer grants managed transfers access to one Host directory and named
// SSH destinations. An empty Root disables the use case. Credentials stay in
// Host configuration; MCP arguments cannot choose key or trust database paths.
type FileTransfer struct {
	Root string                     `toml:"root,omitempty"`
	SSH  map[string]FileTransferSSH `toml:"ssh,omitempty"`
	// ProfileGrants defines the account, peer and operations approved for
	// authenticated clients using a dedicated SSH connection.
	ProfileGrants map[string]ProfileFilePolicy `toml:"profile_grants,omitempty"`
	// ChannelGrants are durable rules keyed by immutable Channel ID. The owner
	// publishes them only against a matching, explicitly verified binding.
	ChannelGrants map[string]ChannelFilePolicy `toml:"channel_grants,omitempty"`
	// LiveSessions takes effect only upon explicit management reload.
	LiveSessions map[string]LiveFilePolicy `toml:"live_sessions,omitempty"`
}

// ChannelFilePolicy pins the operator-approved connection definition independently
// of the catalog. Renaming the Channel preserves the rule. Changing the target
// requires reviewing and publishing new permissions on the executing Host.
type ChannelFilePolicy struct {
	ChannelTarget
	Allow []FilePermission `toml:"allow"`
}

// ChannelTarget pins an authorization rule to the approved connection definition.
type ChannelTarget struct {
	Endpoint   string `toml:"endpoint"`
	SSHPort    int    `toml:"ssh_port,omitempty"`
	SSHHostKey string `toml:"ssh_host_key,omitempty"`
}

// MatchesTarget checks the saved definition or the snapshot verified at binding.
func (p ChannelTarget) MatchesTarget(c SavedChannel) bool {
	return p.Endpoint == c.Endpoint && p.SSHPort == c.SSHPort && p.SSHHostKey == c.SSHHostKey &&
		(c.Backend == "serial" || c.Backend == "ssh" && p.SSHHostKey != "")
}

// TerminalAccessRule grants independent terminal operations on a saved target.
// Keys are credential IDs and values identify their exact issuance.
type TerminalAccessRule struct {
	ChannelTarget
	Read  map[string]string `toml:"read,omitempty"`
	Write map[string]string `toml:"write,omitempty"`
	Exec  map[string]string `toml:"exec,omitempty"`
	UBoot map[string]string `toml:"uboot,omitempty"`
	RSP   map[string]string `toml:"rsp,omitempty"`
}

// ValidClientID reports whether id is a canonical public credential ID.
func ValidClientID(id string) bool {
	raw, err := hex.DecodeString(strings.TrimPrefix(id, "CL-"))
	return err == nil && len(raw) == 16 && id == "CL-"+hex.EncodeToString(raw)
}

// ValidTerminalOperation reports which terminal grants the Host can publish independently.
func ValidTerminalOperation(operation string) bool {
	return operation == "read" || operation == "write" || operation == "exec" || operation == "uboot" || operation == "rsp"
}

// ValidateGrants checks each operation's bounded set of identity and issuance pairs.
func (r TerminalAccessRule) ValidateGrants() error {
	if err := validateTerminalGrants(r.Read); err != nil {
		return err
	}
	if err := validateTerminalGrants(r.Write); err != nil {
		return err
	}
	if err := validateTerminalGrants(r.Exec); err != nil {
		return err
	}
	if err := validateTerminalGrants(r.UBoot); err != nil {
		return err
	}
	return validateTerminalGrants(r.RSP)
}

func validateTerminalGrants(grants map[string]string) error {
	if len(grants) > 128 {
		return errors.New("too many terminal grants for one Channel")
	}
	for id, tag := range grants {
		if !ValidClientID(id) || !ValidCredentialGeneration(tag) {
			return errors.New("terminal grants require an Agent ID and its credential generation")
		}
	}
	return nil
}

// LiveFilePolicy pairs the opaque Session ID used as its table key with the
// operator-confirmed registration generation. The TOML reference is retained
// verbatim on configuration edits. Reconnecting requires a new grant.
type LiveFilePolicy struct {
	RegistrationGeneration string           `toml:"reference"`
	Allow                  []FilePermission `toml:"allow"`
}

// ProfileFilePolicy identifies the authorized SSH principal separately from
// the connection settings. A profile name or network address is insufficient.
type ProfileFilePolicy struct {
	User    string           `toml:"user"`
	HostKey string           `toml:"host_key"`
	Allow   []FilePermission `toml:"allow"`
}

// MatchesProfile requires the configured account and a canonical OpenSSH
// SHA-256 fingerprint. The SSH handshake verifies the fingerprint itself.
func (p ProfileFilePolicy) MatchesProfile(profile FileTransferSSH) bool {
	return p.User != "" && p.User == profile.User && validHostFingerprint(p.HostKey)
}

// FilePermission permits one transfer direction and protocol for one
// credential issuance. The generation tag cannot authenticate a request.
type FilePermission struct {
	ClientID             string `toml:"client_id"`
	CredentialGeneration string `toml:"credential_generation"`
	Protocol             string `toml:"protocol"`
	Direction            string `toml:"direction"`
}

// FileTransferSSH describes a noninteractive, strictly host-key-checked SSH
// destination. Paths are absolute Host paths; secrets are never tool arguments.
type FileTransferSSH struct {
	User       string `toml:"user"`
	Host       string `toml:"host"`
	Port       int    `toml:"port,omitempty"`
	PrivateKey string `toml:"private_key"`
	KnownHosts string `toml:"known_hosts"`
}

// Connection contains global behavior for clients reacting to device discovery.
//
// DefaultPolicy does not identify a device and never authorizes or prevents an
// explicit user-requested connection. It controls only the default reaction to
// a newly discovered endpoint.
type Connection struct {
	DefaultPolicy string `toml:"default_policy,omitempty"`
}

// ConnectionPolicy resolves the configured default discovery policy.
//
// An omitted default_policy resolves to ask. Any non-empty unsupported value
// returns a clear validation error so callers never silently fall back to a
// different discovery behavior.
func (file File) ConnectionPolicy() (connectionpolicy.Policy, error) {
	return connectionpolicy.FromConfig(file.Connection.DefaultPolicy)
}
