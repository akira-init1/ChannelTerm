package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	"github.com/akira-init1/ChannelTerm/internal/mcp/terminal"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
	gossh "golang.org/x/crypto/ssh"
)

func TestMCPAuthenticatedSSHFileTransfer(t *testing.T) {
	for _, auth := range []string{"password", "publickey"} {
		t.Run(auth, func(t *testing.T) { checkLiveFileTransfer(t, false) })
	}
	t.Run("terminal-exit/password", func(t *testing.T) { checkLiveFileTransfer(t, true) })
}

func TestBindSavedSSHChannelRequiresMatchingAuthenticatedPeerAndLogin(t *testing.T) {
	next, _ := liveFixtureIdentity(t)
	cfg, peer := liveFilePeerWithNextKey(t, "password", 2, next)
	ctx := t.Context()
	catalog := config.ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	m := session.NewManager()
	defer m.Close()
	a, err := app.New(app.Dependencies{Manager: m, Catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	opened, err := a.OpenSSH(app.WithLocalOperator(ctx), app.OpenSSHRequest{Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	// A second key in known_hosts is trusted for new handshakes. A request
	// pinned to that key must not reuse the first server's existing shell.
	pinned := cfg
	pinned.HostKeyFingerprint = gossh.FingerprintSHA256(next.PublicKey())
	reused, err := a.OpenSSH(app.WithLocalOperator(ctx), app.OpenSSHRequest{Config: pinned})
	var stage *sshtransport.StageError
	if !errors.As(err, &stage) || stage.Stage != "host-key" || reused.Info.ID != "" || reused.ResizeOwner != "" {
		t.Fatalf("reused a shell with a different requested peer: result=%+v err=%v", reused, err)
	}
	pinned.HostKeyFingerprint = peer.hostFingerprint
	reused, err = a.OpenSSH(app.WithLocalOperator(ctx), app.OpenSSHRequest{Config: pinned})
	if err != nil || !reused.Reused || reused.Info.Generation != opened.Info.Generation || reused.ResizeOwner != "" {
		t.Fatalf("matching peer did not reuse its original registration: result=%+v err=%v", reused, err)
	}
	human := testControlContext(ctx)
	var original string
	for _, tc := range []struct{ name, user, pin string }{
		{"unpinned", cfg.User, ""},
		{"wrong-key", cfg.User, gossh.FingerprintSHA256(next.PublicKey())},
		{"wrong-account", "other", peer.hostFingerprint},
		{"verified", cfg.User, peer.hostFingerprint},
	} {
		saved, err := catalog.Create(ctx, tc.name, "ssh", tc.user+"@"+cfg.Host, cfg.Port)
		if err != nil {
			t.Fatal(err)
		}
		if tc.pin != "" {
			if err := catalog.PinSSHHostKey(ctx, saved.ID, tc.pin); err != nil {
				t.Fatal(err)
			}
		}
		err = a.BindSavedChannel(human, saved.ID, opened.Info.ID, opened.Info.Generation)
		if (err == nil) != (tc.name == "verified") {
			t.Fatalf("bind %s: %v", tc.name, err)
		}
		if err == nil {
			original = saved.ID
		}
	}
	if peer.authenticated.Load() != 1 || peer.channels.Load() != 1 {
		t.Fatal("binding opened another connection or channel")
	}
	<-peer.pty
	if _, err := a.CloseSession(app.WithLocalOperator(ctx), opened.Info.ID); err != nil {
		t.Fatal(err)
	}
	replacement, err := a.OpenSSH(app.WithLocalOperator(ctx), app.OpenSSHRequest{Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.BindSavedChannel(human, original, replacement.Info.ID, replacement.Info.Generation); err == nil {
		t.Fatal("replacement with another trusted key inherited the saved identity")
	}
	if peer.authenticated.Load() != 2 || peer.channels.Load() != 2 {
		t.Fatal("expected exactly one terminal per authenticated peer")
	}
}
func checkLiveFileTransfer(t *testing.T, terminalExit bool) {
	logins := 1
	if terminalExit {
		logins++
	}
	cfg, peer := liveFilePeer(t, filepath.Base(t.Name()), logins)
	root := t.TempDir()
	path := filepath.Join(t.TempDir(), "config.toml")
	manager := session.NewManager()
	defer manager.Close()
	catalog := config.ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	a, err := app.New(app.Dependencies{Manager: manager, ConfigPath: path, Catalog: catalog, FileTransfer: config.FileTransfer{Root: root}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.CloseFileTransfers(context.Background())
	opened, err := a.OpenSSH(app.WithLocalOperator(t.Context()), app.OpenSSHRequest{Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	id := opened.Info.ID
	saved, err := catalog.Create(t.Context(), "bench", "ssh", cfg.User+"@"+cfg.Host, cfg.Port)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.PinSSHHostKey(t.Context(), saved.ID, peer.hostFingerprint); err != nil {
		t.Fatal(err)
	}
	if err := a.BindSavedChannel(testControlContext(t.Context()), saved.ID, id, opened.Info.Generation); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "source"), fixtureBody, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ManageMasterValve(testControlContext(t.Context()), "open"); err != nil {
		t.Fatal(err)
	}
	all, err := terminal.NewTools(a)
	if err != nil {
		t.Fatal(err)
	}
	registry := tool.NewRegistry()
	for _, item := range all {
		if err := registry.Register(item); err != nil {
			t.Fatal(err)
		}
	}
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	issued, token, err := store.AddAgent("fixture", "File agent")
	if err != nil {
		t.Fatal(err)
	}
	agent := app.WithClientAccess(app.WithClientIdentity(t.Context(), session.ClientIdentity{ID: issued.ID, Kind: "agent", Name: "File agent"}), app.ClientAccess{Write: true})
	tag := config.CredentialGenerationTag(token)
	agent = app.WithCredentialGeneration(agent, tag)
	client, closeClient := connectTestClientAs(t, registry, agent)
	defer closeClient()
	human, humanProof, closeHuman := connectTestClientWithProof(t, registry, testControlContext(t.Context()))
	defer closeHuman()
	var next session.OutputCursor
	echo := func() {
		t.Helper()
		result := callTool(t, human, "terminal_write", map[string]any{"session_id": id, "data": "q", "actor": "user"})
		if result.IsError {
			t.Fatal(resultText(t, result))
		}
		terminal, ok := manager.Get(id)
		if !ok {
			t.Fatal("PTY disappeared")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		got, err := terminal.ReadOutput(ctx, next, 1)
		if err != nil || string(got.Data) != "q" {
			t.Fatalf("PTY echo %q: %v", got.Data, err)
		}
		next = got.Next
	}
	echo()
	generation := opened.Info.Generation
	publish := func(target, observed string, allow []config.FilePermission) {
		t.Helper()
		policy := config.LiveFilePolicy{RegistrationGeneration: observed, Allow: allow}
		if err := config.Save(path, config.File{FileTransfer: config.FileTransfer{Root: root, LiveSessions: map[string]config.LiveFilePolicy{target: policy}}}); err != nil {
			t.Fatal(err)
		}
	}
	permit := func(clientID, protocol, direction string) config.FilePermission {
		return config.FilePermission{ClientID: clientID, CredentialGeneration: tag, Protocol: protocol, Direction: direction}
	}
	saveChannelPolicy := func(allow ...config.FilePermission) {
		t.Helper()
		policy := config.ChannelFilePolicy{ChannelTarget: config.ChannelTarget{Endpoint: saved.Endpoint, SSHPort: cfg.Port, SSHHostKey: peer.hostFingerprint}, Allow: allow}
		if err := config.Save(path, config.File{FileTransfer: config.FileTransfer{Root: root, ChannelGrants: map[string]config.ChannelFilePolicy{saved.ID: policy}}}); err != nil {
			t.Fatal(err)
		}
	}
	grant := func(target, clientID string) {
		t.Helper()
		var allow []config.FilePermission
		for _, protocol := range []string{"scp", "sftp"} {
			for _, direction := range []string{"send", "receive"} {
				allow = append(allow, permit(clientID, protocol, direction))
			}
		}
		publish(target, generation, allow)
	}
	args := func(protocol, request, direction, src, dst string) map[string]any {
		return map[string]any{"action": "start", "request_id": request, "transport": protocol, "direction": direction, "session_id": id, "sources": []string{src}, "destination": dst}
	}
	send := args("scp", "upload", "send", "source", "/target")
	send["channel_id"] = saved.ID
	delete(send, "session_id")
	controlQuery := map[string]any{"action": "status", "channel_id": saved.ID}
	if res := callTool(t, client, "terminal_control", controlQuery); !res.IsError {
		t.Fatal("ungranted credential could inspect Channel control")
	}
	deny := func() {
		t.Helper()
		if res := callTool(t, client, "file_transfer", send); !res.IsError {
			t.Fatal("ungranted task admitted")
		}
	}
	deny()
	humanCtx := testControlContext(t.Context())
	publish(id, "SSH-stale", []config.FilePermission{permit(issued.ID, "scp", "send")})
	if err := a.ImportFileGrants(humanCtx); err == nil {
		t.Fatal("granted stale connection reference")
	}
	grant(opened.Info.Metadata.Reference, issued.ID)
	if err := a.ImportFileGrants(humanCtx); err == nil {
		t.Fatal("granted a short reference")
	}
	grant(id, "CL-other")
	if err := a.ImportFileGrants(humanCtx); err != nil {
		t.Fatal(err)
	}
	deny()
	// An unrelated protocol or direction for this same credential cannot authorize SCP send.
	publish(id, generation, []config.FilePermission{permit(issued.ID, "sftp", "send"), permit(issued.ID, "scp", "receive")})
	if err := a.ImportFileGrants(humanCtx); err != nil {
		t.Fatal(err)
	}
	deny()
	grant(id, issued.ID)
	if err := a.ImportFileGrants(agent); !errors.Is(err, app.ErrClientPermissionDenied) {
		t.Fatal("agent changed grant", err)
	}
	deny()
	if err := a.ImportFileGrants(humanCtx); err != nil {
		t.Fatal(err)
	}
	rotated, closeRotated := connectTestClientAs(t, registry, app.WithCredentialGeneration(agent, config.CredentialGenerationTag("replacement-fixture-token")))
	proofResult := callTool(t, client, "terminal_control", controlQuery)
	if proofResult.IsError {
		t.Fatal(resultText(t, proofResult))
	}
	if view := proofResult.StructuredContent.(map[string]any); len(view) != 2 || view["proof"] == nil || view["control"] != nil {
		t.Fatal("file grant exposed terminal status or omitted its proof")
	}
	if res := callTool(t, rotated, "terminal_control", controlQuery); !res.IsError {
		t.Fatal("replacement credential obtained control information")
	}
	proof := proofResult.StructuredContent.(map[string]any)["proof"].(map[string]any)
	if r := callTool(t, client, "terminal_control", map[string]any{"action": "begin", "channel_id": saved.ID, "version": proof["version"]}); !r.IsError {
		t.Fatal("file-only grant started standalone raw control")
	}
	send["session_id"] = id
	if result := callTool(t, client, "file_transfer", send); !result.IsError {
		t.Fatal("accepted both Channel and Session selectors")
	}
	delete(send, "session_id")
	if result := callTool(t, rotated, "file_transfer", send); !result.IsError {
		t.Fatal("new issuance inherited the previous file grant")
	}
	closeRotated()
	reader, closeReader := connectTestClientAs(t, registry, app.WithClientAccess(agent, app.ClientAccess{}))
	if result := callTool(t, reader, "file_transfer", send); !result.IsError {
		t.Fatal("read-only credential started a transfer after receiving a live file grant")
	}
	closeReader()
	plain, _, closePlain := connectFixtureClient(t, registry, agent, false)
	defer closePlain()
	start := func(q map[string]any) string {
		t.Helper()
		res := callTool(t, plain, "file_transfer", q)
		if res.IsError {
			t.Fatal(resultText(t, res))
		}
		return res.StructuredContent.(map[string]any)["status"].(map[string]any)["transfer_id"].(string)
	}
	finish := func(task, action string) map[string]any {
		t.Helper()
		res := callTool(t, client, "file_transfer", map[string]any{"action": action, "transfer_id": task, "wait_ms": 5000})
		if res.IsError {
			t.Fatal(resultText(t, res))
		}
		return res.StructuredContent.(map[string]any)["status"].(map[string]any)
	}
	for _, protocol := range []string{"scp", "sftp"} {
		var uploaded string
		for _, q := range []map[string]any{args(protocol, protocol+"-up", "send", "source", "/target"), args(protocol, protocol+"-down", "receive", "/target", protocol+"-out")} {
			if q["direction"] == "send" {
				delete(q, "session_id")
				q["channel_id"] = saved.ID
			}
			s := finish(start(q), "status")
			digest, ok := s["sha256"].(string)
			raw, digestErr := hex.DecodeString(digest)
			if !ok || digestErr != nil || len(raw) != sha256.Size || s["state"] != "completed" || fmt.Sprint(s["files_verified"]) != "1" {
				t.Fatal(s)
			}
			if q["direction"] == "send" {
				uploaded = digest
			} else if digest != uploaded {
				t.Fatalf("upload and download manifest SHA-256 differ: %s vs %s", uploaded, digest)
			}

		}
		got, err := os.ReadFile(filepath.Join(root, protocol+"-out"))
		if err != nil || !bytes.Equal(got, fixtureBody) {
			t.Fatal("downloaded bytes differ", err)
		}
		echo()
	}
	// The administrator sees the Agent's completed transfers from a normal
	// management call. An operation scoped to the very same device sees only
	// the caller's own tasks, and an ended operation cannot list anything.
	list := callTool(t, human, "file_transfer_list", map[string]any{})
	if list.IsError || len(list.StructuredContent.(map[string]any)["transfers"].([]any)) == 0 {
		t.Fatal("management inventory omitted Agent transfers")
	}
	use := callTool(t, human, "client_instance", map[string]any{"action": "use", "credential": humanProof, "key": "scope-check", "session_id": id, "kind": "operation"})
	if use.IsError {
		t.Fatal(resultText(t, use))
	}
	operation := humanProof
	operation.UseID = use.StructuredContent.(map[string]any)["use"].(map[string]any)["id"].(string)
	query := &protocol.CallToolParams{Name: "file_transfer_list", Arguments: map[string]any{}, Meta: protocol.Meta{"io.channelterm/instance": operation}}
	list, err = human.CallTool(t.Context(), query)
	if err != nil || list.IsError || len(list.StructuredContent.(map[string]any)["transfers"].([]any)) != 0 {
		t.Fatal("scoped manager received foreign transfers", err)
	}
	ended := callTool(t, human, "client_instance", map[string]any{"action": "unuse", "credential": humanProof, "use_id": operation.UseID})
	if ended.IsError {
		t.Fatal(resultText(t, ended))
	}
	list, err = human.CallTool(t.Context(), query)
	if err != nil || !list.IsError {
		t.Fatal("ended operation returned an inventory", err)
	}
	auto := args("", "saved-auto", "receive", "/target", "auto-out")
	delete(auto, "transport")
	delete(auto, "session_id")
	auto["channel"] = saved.Name
	namedControl := map[string]any{"action": "status", "channel": saved.Name}
	if result := callTool(t, client, "terminal_control", namedControl); !result.IsError {
		t.Fatal("file grant disclosed a hidden catalog nickname")
	}
	if result := callTool(t, client, "file_transfer", auto); !result.IsError {
		t.Fatal("file grant allowed an undiscoverable nickname")
	}
	if err := catalog.SetVisibility(t.Context(), store, saved.ID, issued.ID, true); err != nil {
		t.Fatal(err)
	}
	auto["channel_id"] = saved.ID
	if result := callTool(t, client, "file_transfer", auto); !result.IsError {
		t.Fatal("accepted both Channel selectors")
	}
	delete(auto, "channel_id")
	first := start(auto)
	if s := finish(first, "status"); s["state"] != "completed" || s["transport"] != "sftp" {
		t.Fatalf("automatic SSH transfer with both protocols granted: %v", s)
	}
	saveChannelPolicy(permit(issued.ID, "scp", "receive"))
	if err := a.ImportFileGrants(humanCtx); err != nil {
		t.Fatal(err)
	}
	if retry := start(auto); retry != first {
		t.Fatal("grant change reissued an existing transfer")
	}
	if err := catalog.Rename(t.Context(), saved.ID, "renamed", ""); err != nil {
		t.Fatal(err)
	}
	if retry := start(auto); retry != first {
		t.Fatal("renamed Channel lost its original request receipt")
	}
	auto["request_id"], auto["destination"] = "saved-auto-scp", "auto-scp-out"
	if result := callTool(t, client, "file_transfer", auto); !result.IsError {
		t.Fatal("new request admitted with a retired nickname")
	}
	auto["channel"] = "renamed"
	if s := finish(start(auto), "status"); s["state"] != "completed" || s["transport"] != "scp" {
		t.Fatalf("automatic SSH transfer with only SCP granted: %v", s)
	}
	auto["request_id"], auto["direction"], auto["sources"], auto["destination"] = "saved-auto-denied", "send", []string{"source"}, "/target"
	if res := callTool(t, client, "file_transfer", auto); !res.IsError {
		t.Fatal("automatic protocol selection crossed the direction grant")
	}
	grant(id, issued.ID)
	if err := a.ImportFileGrants(humanCtx); err != nil {
		t.Fatal(err)
	}
	peer.reject.Store(true)
	auto["request_id"], auto["direction"], auto["sources"], auto["destination"] = "saved-refused", "receive", []string{"/target"}, "auto-refused"
	before := peer.refused.Load()
	if s := finish(start(auto), "status"); s["state"] != "failed" || s["transport"] != "sftp" || peer.refused.Load() != before+1 {
		t.Fatalf("SSH refusal must end this task after one attempt: %v, refusals %d", s, peer.refused.Load()-before)
	}
	s := finish(start(args("scp", "limit", "receive", "/target", "limit")), "status")
	if s["state"] != "failed" || !strings.Contains(fmt.Sprint(s["error"]), "capacity exhausted") {
		t.Fatal(s)
	}
	peer.reject.Store(false)
	echo()
	for _, action := range []string{"cancel", "status", "takeover", "revoke"} {
		pause := &channelPause{arrived: make(chan struct{}), resume: make(chan struct{})}
		if action == "takeover" {
			peer.pauseNext.Store(pause)
		} else {
			peer.hold.Store(true)
		}
		q := args("sftp", "blocked-"+action, "receive", "/target", "blocked-"+action)
		if action == "status" {
			q["timeout_seconds"] = 1
		}
		task := start(q)
		var pending gossh.NewChannel
		select {
		case <-pause.arrived:
		case pending = <-peer.pending:
		case <-time.After(3 * time.Second):
			t.Fatal("missing blocked channel")
		}
		echo()
		if action == "revoke" {
			saveChannelPolicy(permit(issued.ID, "scp", "receive"))
			if err := a.ReloadChannelFileGrant(humanCtx, saved.ID); err != nil {
				t.Fatalf("owner failed to revoke active permission: %v", err)
			}
		} else if err := a.ImportFileGrants(humanCtx); err != nil {
			t.Fatalf("active grant reload returned %v", err)
		}
		observation := action
		if action == "revoke" {
			deny()
			observation = "status"
		}
		if action == "takeover" {
			readControl := func() map[string]any {
				t.Helper()
				result := callTool(t, human, "terminal_control", map[string]any{"action": "status", "session_id": id})
				if result.IsError {
					t.Fatal(resultText(t, result))
				}
				return result.StructuredContent.(map[string]any)["control"].(map[string]any)
			}
			changeControl := func(action string, state map[string]any) {
				t.Helper()
				q := map[string]any{"action": action, "session_id": id, "version": state["version"]}
				if op, ok := state["operation_id"].(string); ok && op != "" {
					q["operation_id"] = op
				}
				result := callTool(t, human, "terminal_control", q)
				if result.IsError {
					t.Fatal(resultText(t, result))
				}
			}
			changeControl("takeover", readControl())
			deadline := time.Now().Add(3 * time.Second)
			state := readControl()
			for state["state"] == "stopping" && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
				state = readControl()
			}
			if state["state"] != "human" {
				t.Fatal(state)
			}
			stale, err := plain.CallTool(t.Context(), &protocol.CallToolParams{
				Name: "file_transfer", Arguments: args("sftp", "old-scope", "receive", "/target", "old-scope"),
				Meta: protocol.Meta{"io.channelterm/control": proof},
			})
			if err != nil || !stale.IsError {
				t.Fatal("accepted a file request carrying an invalidated terminal proof", err)
			}
			close(pause.resume)
			for _, item := range []struct{ id, path string }{
				{task, "blocked-takeover"},
				{start(args("sftp", "after-takeover", "receive", "/target", "after-takeover")), "after-takeover"},
			} {
				if s := finish(item.id, "status"); s["state"] != "completed" {
					t.Fatal("PTY takeover interrupted independent file task", s)
				}
				body, err := os.ReadFile(filepath.Join(root, item.path))
				if err != nil || !bytes.Equal(body, fixtureBody) {
					t.Fatal("download after PTY takeover differs", err)
				}
			}
			changeControl("allow", state)
			echo()
			continue
		}
		s := finish(task, observation)
		if action == "revoke" && (s["state"] != "cancelled" || s["stop_reason"] != "permission_revoked") {
			t.Fatal(s)
		}
		peer.hold.Store(false)
		if err := pending.Reject(gossh.ResourceShortage, "late reply"); err != nil {
			t.Fatal(err)
		}
		if action == "cancel" && s["state"] != "cancelled" || action == "status" && (s["state"] != "failed" || !strings.Contains(fmt.Sprint(s["error"]), "deadline")) {
			t.Fatal(s)
		}
		echo()
	}
	if filepath.Base(t.Name()) == "publickey" && peer.keyExchanges.Load() < 2 {
		t.Fatal("fixture did not complete SSH rekey")
	}
	if peer.authenticated.Load() != 1 {
		t.Fatalf("authenticated connections %d", peer.authenticated.Load())
	}
	grant(id, "CL-other")
	if err := a.ImportFileGrants(humanCtx); err != nil {
		t.Fatal(err)
	}
	deny()
	grant(id, issued.ID)
	if err := a.ImportFileGrants(humanCtx); err != nil {
		t.Fatal(err)
	}
	peer.hold.Store(true)
	task := start(args("sftp", "owner-closed", "receive", "/target", "owner-closed"))
	select {
	case <-peer.pending:
	case <-time.After(3 * time.Second):
		t.Fatal("missing final channel open")
	}
	if terminalExit {
		if err := (<-peer.pty).Close(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			if _, ok := manager.Get(id); !ok {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("ended PTY remained registered")
			}
			time.Sleep(time.Millisecond)
		}
		if err := a.ImportFileGrants(humanCtx); err != nil {
			t.Fatal(err)
		}
		deny()
		saveChannelPolicy(permit(issued.ID, "sftp", "receive"))
		if err := a.ReloadChannelFileGrant(humanCtx, saved.ID); err != nil {
			t.Fatal(err)
		}
		status := callTool(t, client, "file_transfer", map[string]any{"action": "status", "transfer_id": task})
		if status.IsError || status.StructuredContent.(map[string]any)["status"].(map[string]any)["state"] != "running" {
			t.Fatalf("PTY exit cancelled authorized file use: %v", status)
		}
		if release, err := catalog.ClaimExecution(saved.ID, "ssh", peer.hostFingerprint); !errors.Is(err, config.ErrChannelOwned) {
			if release != nil {
				_ = release()
			}
			t.Fatal("PTY exit released the execution claim during an authorized transfer", err)
		}
		targets, err := a.ReleaseTargets(humanCtx, id)
		if err != nil || len(targets) != 1 || targets[0].Reference != opened.Info.Metadata.Reference {
			t.Fatalf("physical disconnect target: %+v %v", targets, err)
		}
		if err := a.ReleaseRegistration(humanCtx, id, "SSH-stale"); !errors.Is(err, app.ErrSessionNotFound) {
			t.Fatalf("stale disconnect: %v", err)
		}
		if err := a.ReleaseRegistration(humanCtx, id, targets[0].Reference); err != nil {
			t.Fatal(err)
		}
	} else if filepath.Base(t.Name()) == "publickey" {
		if err := peer.socket.Load().Close(); err != nil {
			t.Fatal(err)
		}
	} else if _, err := a.CloseSession(app.WithLocalOperator(t.Context()), id); err != nil {
		t.Fatal(err)
	}
	state := finish(task, "status")
	if state["state"] != "failed" || !strings.Contains(fmt.Sprint(state["error"]), "Session connection closed") {
		t.Fatal(state)
	}
	grant(id, issued.ID)
	if err := a.ImportFileGrants(humanCtx); err == nil {
		t.Fatal("closed Session grant accepted")
	}
	if terminalExit {
		peer.hold.Store(false)
		nextLogin, err := a.OpenSSH(app.WithLocalOperator(t.Context()), app.OpenSSHRequest{Config: cfg})
		if err != nil {
			t.Fatal(err)
		}
		if nextLogin.Reused || nextLogin.Info.ID == id || nextLogin.Info.Metadata.Reference == opened.Info.Metadata.Reference || peer.authenticated.Load() != 2 {
			t.Fatalf("reconnect reused original registration: %+v", nextLogin)
		}
		if err := a.ReleaseRegistration(humanCtx, id, opened.Info.Metadata.Reference); !errors.Is(err, app.ErrSessionNotFound) {
			t.Fatalf("old confirmation matched new login: %v", err)
		}
		id = nextLogin.Info.ID
		generation = nextLogin.Info.Generation
		deadline := time.Now().Add(3 * time.Second)
		for {
			err := a.BindSavedChannel(humanCtx, saved.ID, id, generation)
			if err == nil {
				break
			}
			if !errors.Is(err, config.ErrChannelOwned) || time.Now().After(deadline) {
				t.Fatal("fresh confirmation could not take ownership after cleanup", err)
			}
			time.Sleep(time.Millisecond)
		}
		next = 0
		echo()
		fresh := args("sftp", "after-reconnect", "receive", "/target", "reconnected")
		if res := callTool(t, client, "file_transfer", fresh); !res.IsError {
			t.Fatal("new login inherited the previous file grant")
		}
		grant(id, issued.ID)
		if err := a.ImportFileGrants(humanCtx); err != nil {
			t.Fatal(err)
		}
		if s := finish(start(fresh), "status"); s["state"] != "completed" {
			t.Fatalf("explicit fresh grant failed: %v", s)
		}
	}
}
