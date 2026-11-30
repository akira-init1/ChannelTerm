package app

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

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
	tag := credentialGeneration(ctx)
	if tag == "" || client.ID == "" || client.ParentInstanceID != "" || a.catalog.Path == "" {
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
		if ref := bound[c.ID]; ref != "" && a.verifyChannelTarget(c, ref) == nil {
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
	if err := a.verifyChannelTarget(saved, reference); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.manager.BindResource(sessionID, reference, saved.ID)
}

// A saved ID selects a runtime binding. Current connection facts still have to
// match the saved definition, including the key presented by the SSH peer.
func (a *Application) verifyChannelTarget(saved config.SavedChannel, reference string) error {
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
	return nil
}

// BoundChannelReference captures the verified registration for admission and
// adapter call tracking. It conveys no permission and is never sent to a client.
func (a *Application) BoundChannelReference(id string) string {
	ref := a.manager.ResourceReference(id)
	if ref == "" || a.catalog.Path == "" {
		return ""
	}
	saved, err := a.catalog.ByID(id)
	if err != nil || a.verifyChannelTarget(saved, ref) != nil {
		return ""
	}
	return ref
}

// FileChannelControl reads the control generation needed to start a managed
// transfer by saved ID. A catalog reader cannot obtain this device information
// without a current file permission. The start checks the exact operation again.
func (a *Application) FileChannelControl(ctx context.Context, id string) (proof ControlProof, err error) {
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return ControlProof{}, err
	}
	owner, ok := resultOwnerFromContext(ctx)
	ref := a.BoundChannelReference(id)
	if !ok || ref == "" {
		return ControlProof{}, ErrClientPermissionDenied
	}
	guarded, finish, err := a.GuardSessionCall(ctx, ref)
	if err != nil {
		return ControlProof{}, err
	}
	defer func() {
		if denied := finish(); denied != nil {
			proof, err = ControlProof{}, denied
		}
	}()
	a.transfers.mu.Lock()
	defer a.transfers.mu.Unlock()
	if !owner.local {
		if err := a.validateControlIdentity(ctx, ref); err != nil {
			return ControlProof{}, err
		}
		allowed := false
		for grant := range a.transfers.live[ref] {
			if grant.ClientID == owner.clientID && grant.CredentialGeneration == owner.credential {
				allowed = true
				break
			}
		}
		if !allowed {
			return ControlProof{}, ErrClientPermissionDenied
		}
	}
	status, err := a.SessionControl(guarded, ref)
	return ControlProof{Version: status.Version, OperationID: status.OperationID}, err
}
