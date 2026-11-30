package app

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

type channelVisibilityKey struct{}

// WithChannelCredential binds the authenticated credential generation to
// this request. Protocol arguments may never supply this tag.
func WithChannelCredential(ctx context.Context, tag string) context.Context {
	return context.WithValue(ctx, channelVisibilityKey{}, tag)
}

// ChannelInfo is the public metadata projection of a saved resource.
// Connection hints and credentials stay on the operator's machine.
type ChannelInfo struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Backend      string   `json:"backend"`
	Capabilities []string `json:"capabilities"`
	Permissions  []string `json:"permissions"`
	State        string   `json:"state"`
	Availability string   `json:"availability"`
}

// DiscoverChannels lists only explicitly visible resources of this Host. A
// management credential may inspect all resources. Stdio and delegated
// operation contexts have no independent catalog visibility.
func (a *Application) DiscoverChannels(ctx context.Context) ([]ChannelInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := []ChannelInfo{}
	client := ClientIdentityFromContext(ctx)
	tag, authenticated := ctx.Value(channelVisibilityKey{}).(string)
	if !authenticated || tag == "" || client.ID == "" || client.ParentInstanceID != "" || a.catalog.Path == "" {
		return out, nil
	}
	if err := CheckClientAccess(ctx, ClientRead); err != nil {
		return nil, err
	}
	manage := client.Kind == "user" && CheckClientAccess(ctx, ClientManage) == nil
	var saved []config.SavedChannel
	var err error
	if manage {
		saved, err = a.catalog.List()
	} else {
		saved, err = a.catalog.VisibleTo(client.ID, tag)
	}
	if err != nil {
		return nil, errors.New("Host Channel catalog unavailable")
	}
	bound := a.manager.ActiveResourceBindings()
	for _, c := range saved {
		state, availability := "unbound", "no_bound_session"
		if bound[c.ID] {
			state, availability = "connected", "discovery_only"
		}
		out = append(out, ChannelInfo{
			ID: c.ID, Name: c.Name, Type: "terminal", Backend: c.Backend,
			Capabilities: []string{"terminal.read", "terminal.write"},
			Permissions:  []string{"channel.discover"}, State: state, Availability: availability,
		})
	}
	return out, ctx.Err()
}

// BindSavedChannel records a human-confirmed association with this generation
// of a live terminal. It verifies the configured endpoint and exact registration.
// A catalog nickname, endpoint match or discovery grant alone cannot bind it.
func (a *Application) BindSavedChannel(ctx context.Context, channelID, sessionID, reference string) error {
	if err := checkReleaseAccess(ctx); err != nil {
		return err
	}
	client := ClientIdentityFromContext(ctx)
	if client.ParentInstanceID != "" {
		return ErrClientPermissionDenied
	}
	if client.InstanceID != "" {
		if err := a.validateControlIdentity(ctx, sessionID); err != nil {
			return err
		}
	}
	if a.catalog.Path == "" {
		return errors.New("Host has no saved Channel catalog")
	}
	saved, err := a.catalog.ByID(channelID)
	if err != nil {
		return errors.New("saved Channel unavailable")
	}
	endpoint := saved.Endpoint
	if saved.Backend == "ssh" {
		connection := a.sshConnections.connection(reference)
		if connection == nil {
			return errors.New("Session has no Host-owned SSH connection")
		}
		if saved.SSHHostKey == "" || connection.HostFingerprint() != saved.SSHHostKey {
			return errors.New("saved Channel requires a matching pinned SSH host key")
		}
		user, host, _ := strings.Cut(endpoint, "@")
		endpoint = user + "@" + net.JoinHostPort(host, strconv.Itoa(saved.SSHPort))
	}
	if actual := a.connectionFor(reference); actual != connectionKey(saved.Backend, endpoint) {
		return errors.New("saved Channel and Session endpoints differ")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.manager.BindResource(sessionID, reference, saved.ID)
}
