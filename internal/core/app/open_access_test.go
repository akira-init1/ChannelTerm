package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestOpenAdmissionPrecedesConfiguration(t *testing.T) {
	a, _, now := instanceFixture(t)
	ctx := t.Context()
	local := WithLocalOperator(ctx)
	user := WithClientIdentity(ctx, session.ClientIdentity{ID: "human", Kind: "user"})
	agent := controlTestClient(t, a, "agent", "agent")
	manager := controlTestClient(t, a, "manager", "user")
	openCall, finish, err := a.BeginClientCall(manager, "", "terminal_open_serial", true)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	// Stop at the config resolver so every accepted serial request stays offline.
	stop := errors.New("reached profile resolution")
	a.serial.configPath = func() (string, error) { return "", stop }
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want error
	}{
		{"unbound", ctx, ErrControlRequired},
		{"unregistered stdio", WithStdioObserver(ctx), ErrControlRequired},
		{"identity only", WithLocalOperator(user), ErrControlRequired},
		{"grants only", WithClientAccess(local, ClientAccess{Write: true}), ErrControlRequired},
		{"reader", WithClientAccess(agent, ClientAccess{}), ErrClientPermissionDenied},
		{"writer", agent, ErrClientPermissionDenied},
		{"human writer", WithClientAccess(user, ClientAccess{Write: true}), ErrClientPermissionDenied},
		{"management HTTP", WithClientAccess(user, ClientAccess{Manage: true}), stop},
		{"delegated manager", WithClientIdentity(manager, session.ClientIdentity{ID: "manager", Kind: "user", ParentInstanceID: "parent"}), ErrClientPermissionDenied},
		{"operation proof", WithInstanceProof(manager, InstanceProof{UseID: "operation"}), ErrClientPermissionDenied},
		{"management instance", manager, stop},
		{"management MCP call", openCall, stop},
		{"local operator", local, stop},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := a.OpenSerial(tc.ctx, OpenSerialRequest{}); !errors.Is(err, tc.want) {
				t.Fatalf("OpenSerial = %v, want %v", err, tc.want)
			}
		})
	}
	*now = now.Add(2 * time.Minute)
	if _, err := a.OpenSerial(manager, OpenSerialRequest{}); !errors.Is(err, ErrClientInstance) {
		t.Fatalf("expired instance: %v", err)
	}
	for _, tc := range []struct {
		ctx  context.Context
		want error
	}{
		{ctx, ErrControlRequired},
		{WithClientAccess(user, ClientAccess{Write: true}), ErrClientPermissionDenied},
		{WithClientAccess(agent, ClientAccess{Manage: true}), ErrClientPermissionDenied},
	} {
		if _, err := a.OpenSSH(tc.ctx, OpenSSHRequest{}); !errors.Is(err, tc.want) {
			t.Fatalf("OpenSSH = %v, want %v", err, tc.want)
		}
	}
}
