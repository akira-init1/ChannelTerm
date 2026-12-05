package app

import (
	"context"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestClientAccessRequiresDeclaredAuthority(t *testing.T) {
	ctx := t.Context()
	local := WithLocalOperator(ctx)
	human := WithClientIdentity(ctx, session.ClientIdentity{ID: "operator", Kind: "user"})
	agent := WithClientIdentity(ctx, session.ClientIdentity{ID: "agent", Kind: "agent"})
	all := ClientAccess{Write: true, Manage: true}
	for _, tc := range []struct {
		name                string
		ctx                 context.Context
		read, write, manage bool
	}{
		{"empty", ctx, false, false, false},
		{"unbound HTTP", ExternalControl(local), false, false, false},
		{"stdio", WithStdioObserver(local), true, false, false},
		{"local", local, true, true, true},
		{"identity alone", WithLocalOperator(human), false, false, false},
		{"grant alone", WithClientAccess(local, all), false, false, false},
		{"reader", WithClientAccess(agent, ClientAccess{}), true, false, false},
		{"agent", WithClientAccess(agent, all), true, true, false},
		{"operator", WithClientAccess(human, all), true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for effect, want := range map[ClientEffect]bool{ClientUnknown: false, ClientEffect(255): false, ClientRead: tc.read, ClientWrite: tc.write, ClientManage: tc.manage} {
				if got := CheckClientAccess(tc.ctx, effect); (got == nil) != want {
					t.Errorf("effect %d: error %v, want allowed %t", effect, got, want)
				}
			}
		})
	}
}
