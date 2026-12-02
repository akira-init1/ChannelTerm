package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/mcp/terminal"
	gossh "golang.org/x/crypto/ssh"
)

func TestSavedSSHLoginLifecycle(t *testing.T) {
	cfg, peer := liveFilePeer(t, "publickey", 8)
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	agent, token, err := store.AddAgent("fixture", "automation")
	if err != nil {
		t.Fatal(err)
	}
	_, human, err := store.Register("fixture operator", "user")
	if err != nil {
		t.Fatal(err)
	}
	catalog := config.ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	channel, err := catalog.Create(t.Context(), "bench", "ssh", cfg.User+"@"+cfg.Host, cfg.Port)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.PinSSHHostKey(t.Context(), channel.ID, peer.hostFingerprint); err != nil {
		t.Fatal(err)
	}
	const executor = "fixture-executor"
	start := func(id string) (*app.Application, context.Context, context.Context) {
		t.Helper()
		a, err := app.New(app.Dependencies{Manager: session.NewManager(), LoginClients: store, Catalog: catalog, ExecutorID: id})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
		h := app.NewHostCredentials(store)
		auth := func(value string) context.Context {
			ctx, end, err := h.Authenticate(t.Context(), value)
			if err != nil || ctx == nil {
				t.Fatal("authenticate", err)
			}
			t.Cleanup(end)
			return ctx
		}
		return a, auth(human), auth(token)
	}
	pem, err := os.ReadFile(cfg.PrivateKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.ParsePrivateKey(pem)
	if err != nil {
		t.Fatal(err)
	}
	key := config.SSHLoginGrant{ClientKey: gossh.FingerprintSHA256(signer.PublicKey()), Endpoint: channel.Endpoint, Port: cfg.Port, HostKey: peer.hostFingerprint, PrivateKey: cfg.PrivateKeyPath, KnownHosts: cfg.KnownHostsPath}
	q := app.ChannelLoginPolicy{ChannelID: channel.ID, AgentID: agent.ID, Generation: config.CredentialGenerationTag(token), ExecutorID: executor, Mode: "on-demand", Login: &key}
	a, admin, caller := start(executor)
	publish := func(a *app.Application, admin context.Context, policy app.ChannelLoginPolicy) {
		t.Helper()
		if err := a.SetChannelLoginPolicy(admin, policy); err != nil {
			t.Fatal("publish", err)
		}
	}
	deny := func(a *app.Application, ctx context.Context) {
		t.Helper()
		if _, err := a.ConnectSavedSSH(ctx, channel.ID); !errors.Is(err, app.ErrClientPermissionDenied) {
			t.Fatal("unexpected login result", err)
		}
	}
	deny(a, caller)
	if err := a.SetChannelLoginPolicy(caller, q); !errors.Is(err, app.ErrClientPermissionDenied) {
		t.Fatal("Agent could publish its own login", err)
	}
	publish(a, admin, q)
	if err := catalog.SetVisibility(t.Context(), store, channel.ID, agent.ID, true); err != nil {
		t.Fatal(err)
	}
	view, err := a.DiscoverChannels(caller)
	if err != nil || len(view) != 1 || !slices.Contains(view[0].Permissions, "channel.connect") || peer.authenticated.Load() != 0 {
		t.Fatal("directory projection", view, err)
	}
	deny(a, app.WithStdioObserver(t.Context()))
	var wg sync.WaitGroup
	results := make(chan bool, 6)
	for range cap(results) {
		wg.Go(func() {
			reused, err := a.ConnectSavedSSH(caller, channel.ID)
			if err != nil {
				t.Error("concurrent login", err)
				return
			}
			results <- reused
		})
	}
	wg.Wait()
	close(results)
	created := 0
	for reused := range results {
		if !reused {
			created++
		}
	}
	if created != 1 || peer.authenticated.Load() != 1 || peer.channels.Load() != 1 {
		t.Fatal("duplicate or missing login", created, peer.authenticated.Load(), peer.channels.Load())
	}
	<-peer.pty
	first := a.ListSessions()[0]
	if _, _, err := a.GuardTerminalReadCall(caller, first.ID); err == nil {
		t.Fatal("connection grant disclosed terminal data")
	}
	if _, err := a.ChannelControlProof(caller, channel.ID, ""); err == nil {
		t.Fatal("connection grant returned device control")
	}
	// Exercise the public tool wrapper, including presence, effect and scope.
	_, proof, err := a.RegisterClientInstance(caller, app.InstanceRegistration{Name: "fixture", Entry: "test"})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := terminal.NewTools(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Name() == "channel_connect" {
			input, _ := json.Marshal(map[string]string{"channel_id": channel.ID})
			ctx := app.ExternalControl(app.WithInstanceProof(caller, proof))
			result, err := tool.Call(ctx, input)
			if err != nil || result["reused"] != true || len(result) != 2 {
				t.Fatal("public connect tool", result, err)
			}
			if _, err := tool.Call(ctx, json.RawMessage(`{"host":"arbitrary.invalid"}`)); err == nil {
				t.Fatal("accepted a client-selected endpoint")
			}
		}
	}
	other, otherAdmin, otherCaller := start("")
	otherRule := q
	otherRule.ExecutorID = ""
	publish(other, otherAdmin, otherRule)
	if _, err := other.ConnectSavedSSH(otherCaller, channel.ID); !errors.Is(err, config.ErrChannelOwned) || peer.authenticated.Load() != 1 {
		t.Fatal("competing Host attempted login", err)
	}
	originalTrust, err := os.ReadFile(cfg.KnownHostsPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.KnownHostsPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ConnectSavedSSH(caller, channel.ID); err == nil {
		t.Fatal("reused after removing trust")
	}
	if err := os.WriteFile(cfg.KnownHostsPath, originalTrust, 0600); err != nil {
		t.Fatal(err)
	}
	replacementSigner, replacement := liveFixtureIdentity(t)
	changed := key
	changed.PrivateKey = replacement
	rotatedKey := q
	rotatedKey.Login = &changed
	publish(a, admin, rotatedKey)
	if _, err := a.ConnectSavedSSH(caller, channel.ID); err == nil || peer.authenticated.Load() != 1 {
		t.Fatal("new SSH key silently reused old login", err)
	}
	changed.ClientKey = gossh.FingerprintSHA256(replacementSigner.PublicKey())
	publish(a, admin, rotatedKey)
	if _, err := a.ConnectSavedSSH(caller, channel.ID); err == nil || peer.authenticated.Load() != 1 {
		t.Fatal("authorized replacement credential reused a different authenticated socket", err)
	}
	if err := a.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	b, admin, caller := start(executor)
	deny(b, caller)
	q.Mode = "persistent"
	publish(b, admin, q)
	if err := b.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	c, admin, caller := start(executor)
	if len(c.ListSessions()) != 0 || peer.authenticated.Load() != 1 {
		t.Fatal("Host startup created device work")
	}
	if reused, err := c.ConnectSavedSSH(caller, channel.ID); err != nil || reused {
		t.Fatal("fresh persistent login", reused, err)
	}
	<-peer.pty
	if next := c.ListSessions()[0]; next.Generation == first.Generation || peer.authenticated.Load() != 2 {
		t.Fatal("old registration survived restart")
	}
	q.Mode, q.Login = "manual", nil
	publish(c, admin, q)
	deny(c, caller)
	if len(c.ListSessions()) != 1 {
		t.Fatal("login withdrawal destroyed an established registration")
	}
	if err := c.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	d, admin, caller := start(executor)
	deny(d, caller)
	// Hold the server's session-channel response after authentication so the
	// operator can withdraw just the login that is still being established.
	q.Mode, q.Login = "persistent", &key
	publish(d, admin, q)
	peer.hold.Store(true)
	done := make(chan error, 1)
	go func() {
		_, err := d.ConnectSavedSSH(caller, channel.ID)
		done <- err
	}()
	select {
	case <-peer.pending:
	case <-time.After(5 * time.Second):
		t.Fatal("login never reached the blocked setup")
	}
	q.Mode, q.Login = "manual", nil
	publish(d, admin, q)
	select {
	case err := <-done:
		if err == nil || len(d.ListSessions()) != 0 {
			t.Fatal("withdrawn setup published a Session", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("withdrawn setup was not cancelled")
	}
	deny(d, caller)
	peer.hold.Store(false)
	q.Mode, q.Login = "on-demand", &key
	publish(d, admin, q)
	if reused, err := d.ConnectSavedSSH(caller, channel.ID); err != nil || reused {
		t.Fatal("cancelled setup retained the resource", err)
	}
	<-peer.pty
	// A running Host still has its transient grant in memory during an
	// offline rotation and restore of the ordinary credential registry.
	prior, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.RotateAgent(agent.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Path, prior, 0600); err != nil {
		t.Fatal(err)
	}
	deny(d, caller)
	deny(other, otherCaller)
}
