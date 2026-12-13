package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// SSHInventoryTarget is a configured identity name and an optional live Session
// for an exact destination. It describes the next login without probing the board.
type SSHInventoryTarget struct {
	Endpoint  string
	Key       string
	Bound     bool
	SessionID string
	Reference string
}

// MergeSSHTargets combines a Host snapshot with saved bindings in endpoint order.
// When includeSaved is false, bindings still determine the key for live targets.
// Invalid bindings are reported alongside valid rows, never as default keys.
func MergeSSHTargets(live []SSHInventoryTarget, settings config.SSH, includeSaved bool) ([]SSHInventoryTarget, error) {
	byEndpoint := make(map[string]SSHInventoryTarget, len(live))
	for _, target := range live {
		target.Key, target.Bound = settings.IdentityName(target.Endpoint)
		byEndpoint[target.Endpoint] = target
	}
	if includeSaved {
		for endpoint, key := range settings.Bindings {
			if _, ok := byEndpoint[endpoint]; !ok {
				byEndpoint[endpoint] = SSHInventoryTarget{Endpoint: endpoint, Key: key, Bound: true}
			}
		}
	}
	targets := make([]SSHInventoryTarget, 0, len(byEndpoint))
	for _, target := range byEndpoint {
		targets = append(targets, target)
	}
	slices.SortFunc(targets, func(a, b SSHInventoryTarget) int { return cmp.Compare(a.Endpoint, b.Endpoint) })
	var problems []error
	valid := targets[:0]
	for _, target := range targets {
		if target.Bound {
			if _, _, _, err := target.Destination(); err != nil {
				problems = append(problems, err)
				continue
			}
			if !config.ValidSSHIdentityName(target.Key) {
				problems = append(problems, fmt.Errorf("invalid managed key name for %q in [ssh.bindings]", target.Endpoint))
				continue
			}
		}
		valid = append(valid, target)
	}
	return valid, errors.Join(problems...)
}

// Destination splits the stored user@host:port form, including bracketed IPv6.
func (t SSHInventoryTarget) Destination() (string, string, int, error) {
	user, address, ok := strings.Cut(t.Endpoint, "@")
	host, p, err := net.SplitHostPort(address)
	if !ok || err != nil {
		return "", "", 0, errors.New("invalid SSH destination in [ssh.bindings]: expected user@host:port (bracket IPv6 addresses)")
	}
	port, err := strconv.Atoi(p)
	if err != nil || port == 0 {
		return "", "", 0, errors.New("invalid port in [ssh.bindings]: use an integer from 1 to 65535")
	}
	// MCP represents the port as an integer. The resulting login must select
	// this exact binding, even when a hand-edited file contains aliases.
	endpoint, err := (sshtransport.Config{User: user, Host: host, Port: port}).Endpoint()
	if err != nil {
		return "", "", 0, fmt.Errorf("invalid SSH destination in [ssh.bindings]: %w", err)
	}
	if endpoint != t.Endpoint {
		return "", "", 0, fmt.Errorf("noncanonical SSH destination in [ssh.bindings]: expected %q", endpoint)
	}
	return user, host, port, nil
}

// ListSSHTargets lists this Host's managed Sessions and local bindings. Missing
// configuration yields the default key for each shared target. No key is opened.
// A non-nil slice with an error contains the usable part of the inventory.
func (a *Application) ListSSHTargets(ctx context.Context) ([]SSHInventoryTarget, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := config.DefaultPath()
	if err != nil {
		return nil, err
	}
	file, err := config.Load(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("cannot read ChannelTerm SSH bindings; check the Host configuration")
	}
	live := []SSHInventoryTarget{}
	for _, s := range a.ListSessions() {
		if s.Metadata.Transport == "ssh" && s.State == session.StateOpen {
			live = append(live, SSHInventoryTarget{Endpoint: s.Metadata.Endpoint, SessionID: s.ID, Reference: s.Metadata.Reference})
		}
	}
	return MergeSSHTargets(live, file.SSH, true)
}
