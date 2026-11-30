package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestManageAgentRequiresAccountAuthorityBeforeStoreAccess(t *testing.T) {
	ctx := t.Context()
	human := session.ClientIdentity{ID: "operator", Kind: "user"}
	management := WithClientAccess(ctx, ClientAccess{Write: true, Manage: true})
	scoped := func(instance, parent, operation string) context.Context {
		client := human
		client.InstanceID, client.ParentInstanceID, client.OperationID = instance, parent, operation
		return WithClientIdentity(management, client)
	}
	cancelled, cancel := context.WithCancel(WithLocalOperator(ctx))
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want error
	}{
		{"missing principal", ctx, ErrClientPermissionDenied},
		{"management flags only", management, ErrClientPermissionDenied},
		{"local marker on HTTP", ExternalControl(WithLocalOperator(ctx)), ErrClientPermissionDenied},
		{"read-only human", WithClientAccess(WithClientIdentity(ctx, human), ClientAccess{}), ErrClientPermissionDenied},
		{"Agent", WithClientIdentity(management, session.ClientIdentity{ID: "agent", Kind: "agent"}), ErrClientPermissionDenied},
		{"terminal instance", scoped("terminal", "", ""), ErrClientPermissionDenied},
		{"delegated instance", scoped("worker", "terminal", ""), ErrClientPermissionDenied},
		{"operation", scoped("", "", "operation"), ErrClientPermissionDenied},
		{"terminal proof", WithInstanceProof(scoped("", "", ""), InstanceProof{}), ErrClientPermissionDenied},
		{"cancelled operator", cancelled, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
			for _, q := range []AgentRequest{{Action: "list"}, {Action: "add", Product: "test", Name: "Test Agent"}} {
				result, err := ManageAgent(tc.ctx, store, q)
				if !errors.Is(err, tc.want) || result.Identity != nil || result.Agents != nil || result.Token != "" {
					t.Fatalf("%s returned data or unexpected error: %v", q.Action, err)
				}
			}
			if _, err := os.Stat(store.Path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rejected operation touched registration store: %v", err)
			}
		})
	}
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	added, err := ManageAgent(WithLocalOperator(ctx), store, AgentRequest{Action: "add", Product: "test", Name: "Test Agent"})
	if err != nil || added.Identity == nil || added.Token == "" {
		t.Fatalf("local issuance failed: %v", err)
	}
	listed, err := ManageAgent(WithClientIdentity(management, human), store, AgentRequest{Action: "list"})
	if err != nil || len(listed.Agents) != 1 || listed.Agents[0].ID != added.Identity.ID || listed.Agents[0].WriteAllowed || listed.Token != "" {
		t.Fatalf("management list failed: %v", err)
	}
}
