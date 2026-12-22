// Package config owns ChannelTerm's persisted connection configuration,
// connection policy, and user preferences.
//
// Configuration is intentionally separate from transports and Sessions. The
// application layer translates a resolved connection profile into the concrete
// transport configuration it needs; user preferences never take part in that
// translation.
package config

import (
	"errors"
	"net/netip"
	"path"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/connectionpolicy"
)

// File is the complete ChannelTerm configuration file.
//
// Host stores local server settings. Serial stores profiles, Connection stores
// discovery policy, Preferences stores adapter-local options and SSH stores
// optional login identity bindings. These sections share one config.toml lifecycle.
//
// Preferences is omitted from TOML until it contains persisted fields, so
// adding this boundary does not rewrite existing configuration into a new
// schema section.
type File struct {
	Host        Host        `toml:"host,omitempty"`
	SSH         SSH         `toml:"ssh,omitempty"`
	Serial      Serial      `toml:"serial"`
	Connection  Connection  `toml:"connection"`
	Preferences Preferences `toml:"preferences,omitempty"`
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

// Host stores process settings for the shared local HTTP server.
type Host struct {
	// KeepDetached protects open Sessions after their last terminal leaves.
	KeepDetached bool   `toml:"keep_detached,omitempty"`
	Listen       string `toml:"listen,omitempty"`
	Path         string `toml:"path,omitempty"`
	// AgentIdleTimeout covers Agent-opened Sessions before human attachment
	// on any automatic Host, plus startup of an empty proxy-launched Host.
	AgentIdleTimeout *int `toml:"agent_idle_timeout,omitempty"`
	// IdleTimeout is in seconds. Zero (the default) adds no delay after detach.
	IdleTimeout *int `toml:"idle_timeout,omitempty"`
}

// AgentIdleSeconds returns the idle limit for Agent-only use.
func (h Host) AgentIdleSeconds() int {
	if h.AgentIdleTimeout != nil {
		return *h.AgentIdleTimeout
	}
	return 300
}

// IdleSeconds returns the configured grace period for an automatically started Host.
func (h Host) IdleSeconds() int {
	if h.IdleTimeout != nil {
		return *h.IdleTimeout
	}
	return 0
}

// Validate checks settings before a Host can start or persist them.
func (h Host) Validate() error {
	if h.Listen != "" {
		addr, err := netip.ParseAddrPort(h.Listen)
		if err != nil || addr.Addr().Is4In6() || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" || addr.Port() == 0 || addr.String() != h.Listen {
			return errors.New("host.listen requires a canonical loopback IP and port (1..65535)")
		}
	}
	if h.Path != "" {
		if h.Path == "/" || !strings.HasPrefix(h.Path, "/") || path.Clean(h.Path) != h.Path || len(h.Path) > 256 {
			return errors.New("host.path requires a clean absolute HTTP path")
		}
		for _, r := range h.Path {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/-_.~", r)) {
				return errors.New("unsupported character in host.path")
			}
		}
	}

	if n := h.AgentIdleSeconds(); n < 1 || n > 2147483647 {
		return errors.New("host.agent_idle_timeout must be 1..2147483647 seconds")
	}
	if n := h.IdleSeconds(); n < 0 || n > 2147483647 {
		return errors.New("host.idle_timeout must be 0..2147483647 seconds")
	}
	return nil
}
