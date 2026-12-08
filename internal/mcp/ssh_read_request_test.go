package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/mcp/terminal"
)

// Run on the fixture's actual verified socket. Each participant has its own
// registry entry, credential issuance and independent login delegation.
func testSSHReadRequests(t *testing.T, a *app.Application, admin context.Context, store config.ClientStore, catalog config.ChannelCatalog, policy app.ChannelLoginPolicy) {
	agent := func(t *testing.T) (context.Context, app.ChannelLoginPolicy) {
		t.Helper()
		identity, token, err := store.AddAgent("fixture", "read review")
		if err != nil {
			t.Fatal(err)
		}
		q := policy
		q.AgentID, q.Generation = identity.ID, config.CredentialGenerationTag(token)
		if err := catalog.SetVisibility(t.Context(), store, q.ChannelID, q.AgentID, true); err != nil {
			t.Fatal(err)
		}
		if err := a.SetChannelLoginPolicy(admin, q); err != nil {
			t.Fatal(err)
		}
		ctx, done, err := app.NewHostCredentials(store).Authenticate(t.Context(), token)
		if err != nil || ctx == nil {
			t.Fatal("authentication", err)
		}
		t.Cleanup(done)
		return ctx, q
	}
	first, owner := agent(t)
	other, _ := agent(t)
	// A different device already has an independently managed grant for A.
	// No connection to this catalog-only fixture should be opened.
	second, err := catalog.Create(t.Context(), "separate fixture", "ssh", "fixture@other.invalid", 22)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.PinSSHHostKey(t.Context(), second.ID, policy.Login.HostKey); err != nil {
		t.Fatal(err)
	}
	separate := config.SSHBusinessGrant{Endpoint: second.Endpoint, Port: 22, HostKey: policy.Login.HostKey, Exec: true}
	if err := a.SetSSHBusinessPolicy(admin, config.SSHBusinessPolicy{ChannelID: second.ID, AgentID: owner.AgentID, Generation: owner.Generation, ExecutorID: owner.ExecutorID, Grant: &separate}); err != nil {
		t.Fatal(err)
	}
	checkScope := func(approved bool) {
		t.Helper()
		f, err := store.LoginDelegations(t.Context(), owner.AgentID, owner.Generation)
		if err != nil {
			t.Fatal(err)
		}
		original := f.Business[second.ID].Grant
		if original == nil || *original != separate {
			t.Fatal("review changed another device's grant")
		}
		read := f.Business[policy.ChannelID].Grant
		want := config.SSHBusinessGrant{Endpoint: policy.Login.Endpoint, Port: policy.Login.Port, HostKey: policy.Login.HostKey, Read: true}
		if approved && (read == nil || *read != want) || !approved && read != nil {
			t.Fatal("unexpected reviewed device scope", read)
		}
	}
	create := app.SSHReadRequestInput{Action: "create", ChannelID: policy.ChannelID, Operation: "terminal.read"}
	call := func(ctx context.Context, q app.SSHReadRequestInput) app.SSHReadReceipt {
		t.Helper()
		r, err := a.SSHReadRequest(ctx, q)
		if err != nil {
			t.Fatal(q.Action, err)
		}
		return r
	}
	pending := call(first, create)
	if pending.State != "pending" || pending.ID == "" || call(first, create).ID != pending.ID {
		t.Fatal("duplicate receipt", pending)
	}
	query := app.SSHReadRequestInput{Action: "status", RequestID: pending.ID}
	for _, action := range []string{"status", "cancel"} {
		if _, err := a.SSHReadRequest(other, app.SSHReadRequestInput{Action: action, RequestID: pending.ID}); !errors.Is(err, app.ErrClientPermissionDenied) {
			t.Fatal(action, err)
		}
	}
	decision := app.SSHReadDecision{Action: "approve", AgentID: owner.AgentID, Generation: owner.Generation, Version: pending.Version, RequestID: pending.ID}
	if _, err := a.ManageSSHReadRequest(first, decision); !errors.Is(err, app.ErrClientPermissionDenied) {
		t.Fatal("Agent decided request", err)
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			r, err := a.ManageSSHReadRequest(admin, decision)
			if err != nil || r.Request.State != "approved" || len(r.Request.Events) != 2 {
				t.Error("approval CAS", r, err)
			}
		})
	}
	wg.Wait()
	checkScope(true)
	saved := call(first, query)
	if saved.State != "approved" || !saved.PermissionSaved || saved.Access != "verified_connect_required" {
		t.Fatal("premature activation", saved)
	}
	if reused, err := a.ConnectSavedSSH(first, policy.ChannelID); err != nil || !reused {
		t.Fatal("activate", reused, err)
	}
	if r := call(first, query); r.Access != "effective" {
		t.Fatal("activation", r)
	}
	original, err := catalog.ByID(owner.ChannelID)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.RenameReviewed(t.Context(), original, "renamed test fixture"); err != nil {
		t.Fatal(err)
	}
	if r := call(first, query); !r.PermissionSaved || r.Access != "effective" {
		t.Fatal("display name change hid an effective pinned grant", r)
	}
	if err := catalog.Rename(t.Context(), original.ID, original.Name, ""); err != nil {
		t.Fatal(err)
	}
	tools, err := terminal.NewTools(a)
	if err != nil {
		t.Fatal(err)
	}
	input, err := json.Marshal(map[string]string{"channel_id": policy.ChannelID})
	if err != nil {
		t.Fatal(err)
	}
	read := func(ctx context.Context, allowed bool) {
		t.Helper()
		for _, tool := range tools {
			if tool.Name() == "terminal_read" {
				data, err := tool.Call(app.ExternalControl(ctx), input)
				if allowed && (err != nil || data == nil) || !allowed && (!errors.Is(err, app.ErrClientPermissionDenied) || data != nil) {
					t.Fatal("fresh terminal read", allowed, err)
				}
				return
			}
		}
		t.Fatal("missing terminal_read tool")
	}
	read(first, true)
	read(other, false)
	if _, _, err := a.ResolveChannelRead(other, policy.ChannelID, "", ""); err != app.ErrRequestableSSHRead {
		t.Fatal("other Agent", err)
	}
	decision.Action, decision.Version = "revoke", call(first, query).Version
	if _, err := a.ManageSSHReadRequest(admin, decision); err != nil {
		t.Fatal(err)
	}
	if r := call(first, query); r.State != "revoked" || r.PermissionSaved {
		t.Fatal(r)
	}
	checkScope(false)
	if _, _, err := a.ResolveChannelRead(first, policy.ChannelID, "", ""); err != app.ErrRequestableSSHRead {
		t.Fatal("late read after revoke", err)
	}
	// A delayed approval (including an idempotent retry) cannot restore
	// the saved read after a later revocation.
	decision.Action, decision.Version = "approve", pending.Version
	if r, err := a.ManageSSHReadRequest(admin, decision); err != nil || r.Request.State != "revoked" {
		t.Fatal("delayed approval after revoke", r, err)
	}
	if r := call(first, query); r.PermissionSaved || r.Access == "effective" {
		t.Fatal("late approval restored grant", r)
	}
	read(first, false)
	for _, tool := range tools {
		if tool.Name() != "authorization_request" {
			continue
		}
		for _, payload := range []string{
			`{"action":"approve"}`, `{"action":"create","approved":true}`,
			`{"action":"status","agent_id":"another","request_id":"unknown"}`,
			`{"action":"create","operation":"terminal.write","channel_id":"hidden"}`,
			`{"action":"create","decision":"accept"}`,
		} {
			if _, err := tool.Call(first, json.RawMessage(payload)); err == nil {
				t.Fatalf("accepted forged request %s", payload)
			}
		}
	}
	for _, reason := range []string{"deny", "cancel", "master", "channel", "visibility", "trust", "rotate", "retire", "delete", "restart", "business", "race", "expiry", "rate", "temporary source"} {
		t.Run(reason, func(t *testing.T) {
			ctx, q := agent(t)
			p, err := a.SSHReadRequest(ctx, create)
			if err != nil {
				t.Fatal(err)
			}
			d := app.SSHReadDecision{Action: "approve", AgentID: q.AgentID, Generation: q.Generation, Version: p.Version, RequestID: p.ID}
			switch reason {
			case "deny":
				d.Action = "deny"
				if _, err := a.ManageSSHReadRequest(admin, d); err != nil {
					t.Fatal(err)
				}
				if r := call(ctx, create); r.ID != p.ID || r.State != "denied" {
					t.Fatal("denial cooldown", r)
				}
			case "cancel":
				call(ctx, app.SSHReadRequestInput{Action: "cancel", RequestID: p.ID})
				if _, err := a.ManageSSHReadRequest(admin, d); err == nil {
					t.Fatal("cancelled review granted")
				}
			case "master", "channel":
				toggle := func(action string) error {
					if reason == "master" {
						_, err := a.ManageMasterValve(admin, action)
						return err
					}
					_, err := a.ManageChannelValve(admin, q.ChannelID, action)
					return err
				}
				if err := toggle("close"); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := toggle("open"); err != nil {
						t.Error(err)
					}
				})
				if reason == "master" {
					if _, err := a.SSHReadRequest(ctx, app.SSHReadRequestInput{Action: "status", RequestID: p.ID}); !errors.Is(err, app.ErrValveClosed) {
						t.Fatal("closed master valve returned a receipt", err)
					}
				}
				if _, err := a.ManageSSHReadRequest(admin, d); err == nil {
					t.Fatal("closed valve granted")
				}
			case "visibility":
				if err := catalog.SetVisibility(ctx, store, q.ChannelID, q.AgentID, false); err != nil {
					t.Fatal(err)
				}
				if _, err := a.SSHReadRequest(ctx, create); !errors.Is(err, app.ErrClientPermissionDenied) {
					t.Fatal(err)
				}
				if _, err := a.ManageSSHReadRequest(admin, d); err == nil {
					t.Fatal("hidden target granted")
				}
			case "trust":
				data, err := os.ReadFile(q.Login.KnownHosts)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(q.Login.KnownHosts, nil, 0600); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := os.WriteFile(q.Login.KnownHosts, data, 0600); err != nil {
						t.Error(err)
					}
				})
				if _, err := a.ManageSSHReadRequest(admin, d); err == nil {
					t.Fatal("changed trust granted")
				}
			case "rotate", "retire", "delete":
				var err error
				switch reason {
				case "rotate":
					_, _, err = store.RotateAgent(q.AgentID)
				case "retire":
					_, err = store.RevokeAgent(q.AgentID)
				case "delete":
					_, err = store.RemoveAgent(q.AgentID)
				}
				if err != nil {
					t.Fatal(err)
				}
				if _, err := a.ManageSSHReadRequest(admin, d); err == nil {
					t.Fatal("retired issuance granted")
				}
			case "restart":
				fresh, err := app.New(app.Dependencies{Manager: session.NewManager(), LoginClients: store, Catalog: catalog, ExecutorID: q.ExecutorID})
				if err != nil {
					t.Fatal(err)
				}
				defer fresh.Shutdown(context.Background())
				if r, err := fresh.ManageSSHReadRequest(admin, app.SSHReadDecision{Action: "inspect", AgentID: q.AgentID, RequestID: p.ID}); err != nil || r.Request.State != "stale" {
					t.Fatal(r, err)
				}
			case "business":
				pol := config.SSHBusinessPolicy{AgentID: q.AgentID, Generation: q.Generation, ExecutorID: q.ExecutorID, ChannelID: q.ChannelID}
				if err := a.SetSSHBusinessPolicy(admin, pol); err != nil {
					t.Fatal(err)
				}
				if _, err := a.ManageSSHReadRequest(admin, d); err == nil {
					t.Fatal("changed policy approved")
				}
			case "expiry":
				err := store.UpdateSSHAuthority(ctx, q.AgentID, q.Generation, func(f *config.SSHLoginAuthority) (bool, error) {
					f.ReadRequests[p.ID].Deadline = time.Now().Add(-time.Second)
					return true, nil
				})
				if err != nil {
					t.Fatal(err)
				}
				if r, err := a.ManageSSHReadRequest(admin, d); err == nil || r.Request.State != "expired" {
					t.Fatal("expired", r, err)
				}
			case "rate":
				for i := 0; i < 4; i++ {
					if _, err := a.SSHReadRequest(ctx, app.SSHReadRequestInput{Action: "cancel", RequestID: p.ID}); err != nil {
						t.Fatal(err)
					}
					p, err = a.SSHReadRequest(ctx, create)
					if (i == 3) != (err != nil) {
						t.Fatal("request rate", i, err)
					}
				}
			case "temporary source":
				if _, err := a.ManageSSHReadRequest(admin, d); err != nil {
					t.Fatal(err)
				}
				if _, err := a.ConnectSavedSSH(ctx, q.ChannelID); err != nil {
					t.Fatal(err)
				}
				view, err := a.ManageBusinessGrants(admin, app.BusinessGrantRequest{Action: "inspect", AgentID: q.AgentID, ChannelID: q.ChannelID})
				if err != nil {
					t.Fatal(err)
				}
				edit := app.BusinessGrantRequest{Action: "grant", AgentID: q.AgentID, ChannelID: q.ChannelID, ExecutorID: q.ExecutorID, Generation: q.Generation, Operation: "terminal.read", Lifetime: "temporary", Registration: view.Registration, Target: &view.Channel}
				if _, err := a.ManageBusinessGrants(admin, edit); err != nil {
					t.Fatal(err)
				}
				d.Action = "revoke"
				d.Version = call(ctx, app.SSHReadRequestInput{Action: "status", RequestID: p.ID}).Version
				if _, err := a.ManageSSHReadRequest(admin, d); err != nil {
					t.Fatal(err)
				}
				if _, _, err := a.ResolveChannelRead(ctx, q.ChannelID, "", ""); err != nil {
					t.Fatal("independent temporary read lost", err)
				}
				receipt := call(ctx, app.SSHReadRequestInput{Action: "status", RequestID: p.ID})
				if receipt.State != "revoked" || receipt.PermissionSaved || receipt.Access != "effective" {
					t.Fatal("receipt must distinguish withdrawal from independent read access", receipt)
				}
			case "race":
				results := make(chan error, 2)
				for _, action := range []string{"approve", "deny"} {
					go func() {
						request := d
						request.Action = action
						_, err := a.ManageSSHReadRequest(admin, request)
						results <- err
					}()
				}
				if x, y := <-results, <-results; (x == nil) == (y == nil) {
					t.Fatal("decision race", x, y)
				}
			}
		})
	}
}
