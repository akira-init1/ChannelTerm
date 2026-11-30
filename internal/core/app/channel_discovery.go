package app

import (
	"context"
	"errors"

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
	for _, c := range saved {
		out = append(out, ChannelInfo{
			ID: c.ID, Name: c.Name, Type: "terminal", Backend: c.Backend,
			Capabilities: []string{"terminal.read", "terminal.write"},
			Permissions:  []string{"channel.discover"}, State: "unbound", Availability: "no_bound_session",
		})
	}
	return out, ctx.Err()
}
