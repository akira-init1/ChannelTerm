package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTaskInterruptedCLIObservesAndAcknowledgesOneLocalRecord(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	s, err := config.DefaultTaskInterruptions()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.Directory, 0700); err != nil {
		t.Fatal(err)
	}
	const id = "FT-AAAAAAAAAAAAAAAAAAAAAAAAAA"
	if err := os.WriteFile(filepath.Join(s.Directory, id+".pending"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	call := func(args ...string) error {
		out.Reset()
		return Run(t.Context(), append([]string{"task", "interrupted"}, args...), nil, &out, io.Discard)
	}
	if err := call(); err != nil || !strings.Contains(out.String(), id) || !strings.Contains(out.String(), "unknown") {
		t.Fatal(out.String(), err)
	}
	if err := call("acknowledge", "../other"); err == nil {
		t.Fatal("accepted invalid record selector")
	}
	if err := call("acknowledge", id); err != nil {
		t.Fatal(err)
	}
	if err := call(); err != nil || strings.TrimSpace(out.String()) != "[]" {
		t.Fatal(out.String(), err)
	}
}

func TestControlResultOverHTTPUsesOriginalRegistration(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	human, closeHuman := newAttachTestPeer(t, host.server.URL, "user")
	defer closeHuman()
	agent, closeAgent := newAttachTestAgent(t, host.server.URL)
	defer closeAgent()

	ctx := t.Context()
	var status struct{ Control app.ControlStatus }
	if err := human.controlCall(ctx, map[string]any{"action": "status", "session_id": "board"}, &status); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"action": "begin", "session_id": "board", "version": status.Control.Version}
	if err := human.controlCall(ctx, args, &status); err != nil || status.Control.OperationID == "" {
		t.Fatal("operator did not acquire control", status, err)
	}
	const agentID = "CL-abcdef0123456789abcdef0123456789"
	generation := host.application.ListSessions()[0].Generation
	if err := host.application.SetTemporaryTerminalAccess(testManagementContext(t), "board", generation, "read", agentID, ""); err != nil {
		t.Fatal(err)
	}
	var business struct{ Control map[string]any }
	if err := agent.controlCall(ctx, map[string]any{"action": "status", "session_id": "board"}, &business); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"version": status.Control.Version, "operation_id": status.Control.OperationID}
	if !reflect.DeepEqual(business.Control, want) {
		t.Fatal("write-only caller received unexpected control fields", business.Control)
	}
	grantTestSessionAccess(t, host.application, "board", agentID, "fixture-attach-agent", "read")
	args["action"], args["version"], args["operation_id"] = "takeover", status.Control.Version, status.Control.OperationID
	var reply struct{ Result app.ControlResult }
	if err := human.controlCall(ctx, args, &reply); err != nil {
		t.Fatal(err)
	}
	args["action"] = "result"
	for deadline := time.Now().Add(3 * time.Second); ; {
		if err := agent.controlCall(ctx, args, &reply); err != nil {
			t.Fatal("original reader lost its receipt", err)
		}
		if reply.Result.Status == "taken_over" && reply.Result.RequestedBy.ID != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("takeover did not finish", reply)
		}
		time.Sleep(time.Millisecond)
	}
	original := reply.Result
	if _, err := host.application.CloseSession(app.WithLocalOperator(ctx), "board"); err != nil {
		t.Fatal(err)
	}
	if err := human.controlCall(ctx, args, &reply); err != nil || reply.Result != original {
		t.Fatal("missing closed-registration receipt", reply, err)
	}
	registerArbitrationSession(t, host.manager, "board")
	grantTestSessionAccess(t, host.application, "board", agentID, "fixture-attach-agent", "read")
	if err := agent.controlCall(ctx, map[string]any{"action": "status", "session_id": "board"}, &status); err != nil || status.Control.Version == original.Version {
		t.Fatal("missing successor control", status, err)
	}
	hidden := agent.controlCall(ctx, args, &reply)
	args["version"] = "unknown"
	absent := agent.controlCall(ctx, args, &reply)
	if hidden == nil || absent == nil || hidden.Error() != absent.Error() {
		t.Fatalf("successor grant exposed original result: hidden=%v absent=%v", hidden, absent)
	}
}

func TestFileReloadThroughHostPreservesConnectedMCPSessions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	manager := session.NewManager()
	defer manager.Close()
	catalog := config.ChannelCatalog{Path: filepath.Join(dir, "channels.json")}
	saved, err := catalog.Create(t.Context(), "bench", "serial", "serial", 0)
	if err != nil {
		t.Fatal(err)
	}
	serial := newAttachTestTransport()
	for _, kind := range []string{"serial", "ssh"} {
		stream := serial
		if kind == "ssh" {
			stream = newAttachTestTransport()
		}
		board, err := session.New("live-"+kind, stream)
		if err != nil {
			t.Fatal(err)
		}
		if err := manager.RegisterWithMetadata(board, session.SessionMetadata{Transport: kind, Endpoint: kind}); err != nil {
			t.Fatal(err)
		}
	}
	a, err := app.New(app.Dependencies{Manager: manager, Catalog: catalog, ConfigPath: path, Devices: newTestDeviceRegistry(t)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ManageMasterValve(testManagementContext(t), "open"); err != nil {
		t.Fatal(err)
	}
	registry, err := newMCPRegistryForApplication(a)
	if err != nil {
		t.Fatal(err)
	}
	store := config.ClientStore{Path: filepath.Join(dir, "clients.json")}
	operator, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	identity, agent, err := store.AddAgent("private", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetWriteAllowed(identity.ID, true); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- serveMCPHTTP(ctx, registry, listener, "/custom", store, false, io.Discard, true, guiapi.NewHandler(a), a)
	}()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	endpoint := "http://" + listener.Addr().String() + "/custom"
	transport, err := newBearerTokenTransport(endpoint, agent)
	if err != nil {
		t.Fatal(err)
	}
	client := protocol.NewClient(&protocol.Implementation{Name: "reload-test", Version: "test"}, nil)
	peer, err := client.Connect(ctx, &protocol.StreamableClientTransport{Endpoint: endpoint, DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: transport}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	list := func() []mcpListedSession {
		t.Helper()
		var result struct {
			Sessions []mcpListedSession `json:"sessions"`
		}
		if err := callMCPTool(ctx, peer, "terminal_list_sessions", map[string]any{}, &result); err != nil {
			t.Fatal(err)
		}
		return result.Sessions
	}
	if initial := list(); len(initial) != 0 {
		t.Fatal("ungranted temporary registration visible", initial)
	}
	for _, info := range manager.ListInfo() {
		args := []string{"agent", "session-access", "--endpoint", endpoint, "read", "grant", info.ID, info.Generation, identity.ID, config.CredentialGenerationTag(agent)}
		t.Setenv(httpAuthTokenEnvVar, agent)
		if err := Run(ctx, args, nil, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "403") {
			t.Fatal("agent changed temporary permission", err)
		}
		t.Setenv(httpAuthTokenEnvVar, operator)
		stale := append([]string(nil), args...)
		stale[len(stale)-1] = config.CredentialGenerationTag("stale-fixture-credential")
		if err := Run(ctx, stale, nil, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "409") {
			t.Fatal("Host accepted a stale credential reference", err)
		}
		if err := Run(ctx, args, nil, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
		for _, operation := range []string{"uboot", "rsp"} {
			args[4], args[5] = operation, "grant"
			err := Run(ctx, args, nil, io.Discard, io.Discard)
			if info.Metadata.Transport == "ssh" {
				if err == nil {
					t.Fatal("accepted serial-only permission on SSH", operation)
				}
				continue
			}
			if err != nil {
				t.Fatal("grant serial permission", operation, err)
			}
			args[5] = "revoke"
			if err := Run(ctx, args[:len(args)-1], nil, io.Discard, io.Discard); err != nil {
				t.Fatal("withdraw serial permission", operation, err)
			}
		}
	}
	before := list()
	if len(before) != 2 {
		t.Fatalf("expected two live Sessions: %+v", before)
	}
	serialRef, _ := manager.Reference("live-serial")
	serialGen, _ := manager.RegistrationIdentity("live-serial", serialRef)
	readArgs := []string{"agent", "session-access", "--endpoint", endpoint, "read", "revoke", "live-serial", serialGen, identity.ID}
	if err := Run(ctx, readArgs, nil, io.Discard, io.Discard); err != nil || len(list()) != 1 {
		t.Fatal("temporary withdrawal on the existing client", err)
	}
	readArgs[5] = "grant"
	if err := Run(ctx, append(readArgs, config.CredentialGenerationTag(agent)), nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(path, config.File{FileTransfer: config.FileTransfer{Root: t.TempDir()}}); err != nil {
		t.Fatal(err)
	}
	reload := func(token string, extra ...string) error {
		t.Helper()
		t.Setenv(httpAuthTokenEnvVar, token)
		return Run(ctx, append([]string{"file", "reload", "--import-grants", "--endpoint", endpoint}, extra...), nil, io.Discard, io.Discard)
	}
	if err := reload(agent); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("write-enabled Agent reload: %v", err)
	}
	if err := reload("invalid-token"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("unauthenticated reload: %v", err)
	}
	if err := reload(operator); err != nil {
		t.Fatal(err)
	}
	if after := list(); !reflect.DeepEqual(before, after) {
		t.Fatalf("Session registrations changed: before %+v after %+v", before, after)
	}
	if err := reload(agent, "--channel-id", saved.ID); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatal("agent requested Channel publication", err)
	}
	if err := reload(operator, "--channel-id", ""); err == nil {
		t.Fatal("empty Channel selector applied a Host-wide reload")
	}
	if err := reload(operator, "--channel-id", saved.ID); err == nil || !strings.Contains(err.Error(), "does not own") {
		t.Fatal("unbound Host acknowledged Channel publication", err)
	}
	publishTerminal := func(token string) error {
		t.Helper()
		t.Setenv(httpAuthTokenEnvVar, token)
		return Run(ctx, []string{"channel", "reload-terminal", saved.ID, "--endpoint", endpoint}, nil, io.Discard, io.Discard)
	}
	if err := publishTerminal(operator); err == nil || !strings.Contains(err.Error(), "does not own") {
		t.Fatal("terminal publication confirmed by a non-owner", err)
	}
	human := app.WithClientAccess(app.WithClientIdentity(ctx, session.ClientIdentity{ID: "operator", Kind: "user"}), app.ClientAccess{Manage: true})
	for _, info := range manager.ListInfo() {
		if info.Metadata.Transport == "serial" {
			if err := a.BindSavedChannel(human, saved.ID, info.ID, info.Generation); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := reload(operator, "--channel-id", saved.ID); err != nil {
		t.Fatal("executing Host rejected publication", err)
	}
	read := func() error {
		var result map[string]any
		return callMCPTool(ctx, peer, "terminal_read", map[string]any{"session_id": "live-serial"}, &result)
	}
	if err := read(); err == nil || len(list()) != 1 {
		t.Fatal("ungranted bound terminal visible to an Agent", err)
	}
	streamRead := func(name string, args map[string]any) (map[string]any, error) {
		var result map[string]any
		err := callMCPTool(ctx, peer, name, args, &result)
		return result, err
	}
	if _, err := streamRead("terminal_read", map[string]any{"channel_id": saved.ID}); err == nil {
		t.Fatal("Channel ID granted terminal access before publication")
	}
	terminalRule := config.TerminalAccessRule{ChannelTarget: config.ChannelTarget{Endpoint: saved.Endpoint}, Read: map[string]string{identity.ID: config.CredentialGenerationTag(agent)}}
	if err := config.Save(path, config.File{TerminalAccess: map[string]config.TerminalAccessRule{saved.ID: terminalRule}}); err != nil {
		t.Fatal(err)
	}
	if err := publishTerminal(agent); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatal("Agent published its own terminal permission", err)
	}
	if err := store.SetWriteAllowed(identity.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := publishTerminal(operator); err != nil {
		t.Fatal(err)
	}
	if err := read(); err != nil || len(list()) != 2 {
		t.Fatal("read-only Agent could not observe the published Channel", err)
	}
	if _, err := streamRead("terminal_read", map[string]any{"channel": saved.Name}); err == nil {
		t.Fatal("an undiscoverable nickname selected a Channel")
	}
	initial, err := streamRead("terminal_read", map[string]any{"channel_id": saved.ID})
	if err != nil {
		t.Fatal(err)
	}
	gen, ok := initial["registration_generation"].(string)
	if !ok || gen == "" {
		t.Fatalf("missing original cursor generation: %v", initial)
	}
	if err := catalog.SetVisibility(ctx, store, saved.ID, identity.ID, true); err != nil {
		t.Fatal(err)
	}
	// A nickname can look like a native endpoint. Explicit selection always goes
	// through the bound Channel and checks this credential's published grants.
	if err := catalog.Rename(ctx, saved.ID, "COM8", ""); err != nil {
		t.Fatal(err)
	}
	t.Setenv(httpAuthTokenEnvVar, agent)
	runSavedAttach := func(flag, value string) error {
		return Run(ctx, []string{"attach", flag, value, "--endpoint", endpoint}, strings.NewReader("\x1dq\r"), io.Discard, io.Discard)
	}
	if err := runSavedAttach("--channel", saved.Name); err == nil {
		t.Fatal("retired nickname still attached")
	}
	if err := runSavedAttach("--channel", "COM8"); err != nil {
		t.Fatal("native-looking saved nickname", err)
	}
	view, err := attachMCPTarget(ctx, endpoint, "channel", "COM8")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	if err := catalog.Rename(ctx, saved.ID, saved.Name, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := view.ReadRecent(ctx, 1); err != nil {
		t.Fatal("rename invalidated an established attachment", err)
	}
	if err := runSavedAttach("--channel-id", saved.ID); err != nil {
		t.Fatal("attach by saved ID", err)
	}
	activity, err := streamRead("terminal_read_activity", map[string]any{"channel": saved.Name})
	if err != nil || activity["registration_generation"] != gen {
		t.Fatal("activity from saved registration", activity, err)
	}
	events, err := streamRead("terminal_session_events", map[string]any{"channel": saved.Name})
	if err != nil || events["registration_generation"] != gen {
		t.Fatal("events from saved registration", events, err)
	}
	board, ok := manager.Get("live-serial")
	if !ok {
		t.Fatal("missing serial fixture")
	}
	board.PublishEvent(session.Event{Type: session.EventFileTransferCancelled, Metadata: map[string]any{"transfer_id": "FT-fixture", "lease_released": true}})
	waitTransfer := func() (map[string]any, error) {
		return streamRead("terminal_wait_file_transfer", map[string]any{"channel": saved.Name, "registration_generation": gen, "transfer_id": "FT-fixture", "cursor": events["next"], "timeout_ms": 1000})
	}
	transfer, err := waitTransfer()
	if err != nil || transfer["state"] != "cancelled" || transfer["registration_generation"] != gen {
		t.Fatal("transfer result on saved registration", transfer, err)
	}
	serial.reads <- []byte("fixture-output")
	result, err := streamRead("terminal_wait", map[string]any{"channel": saved.Name, "registration_generation": gen, "cursor": initial["next"], "timeout_ms": 2000})
	if err != nil || result["data"] != "fixture-output" || result["registration_generation"] != gen {
		t.Fatalf("saved Channel wait: %v %v", result, err)
	}
	for _, args := range []map[string]any{
		{"channel_id": saved.ID, "cursor": 0},
		{"channel_id": saved.ID, "registration_generation": gen, "cursor": nil},
		{"channel": saved.Name, "session_id": "live-ssh"},
		{"channel_id": saved.ID, "SESSION_ID": "live-ssh"},
		{"channel": saved.Name, "channel_id": saved.ID},
	} {
		if _, err := streamRead("terminal_read", args); err == nil {
			t.Fatalf("accepted invalid selector or cursor: %v", args)
		}
	}
	var registered struct{ Credential app.InstanceProof }
	if err := callMCPTool(ctx, peer, "client_instance", map[string]any{"action": "register", "name": "Channel writer", "entry": "test"}, &registered); err != nil {
		t.Fatal(err)
	}
	monitor := map[string]any{"action": "use", "credential": registered.Credential, "key": "panel", "kind": "monitor", "session_id": "live-serial"}
	var monitored struct{ Use app.InstanceUse }
	if err := callMCPTool(ctx, peer, "client_instance", monitor, &monitored); err != nil || monitored.Use.ID == "" {
		t.Fatal("authorized observer registration", err)
	}
	call := func(name string, args map[string]any, proof app.ControlProof, wantSuccess bool) *protocol.CallToolResult {
		t.Helper()
		meta := protocol.Meta{"io.channelterm/instance": registered.Credential}
		if proof.Version != "" {
			meta["io.channelterm/control"] = proof
		}
		reply, err := peer.CallTool(ctx, &protocol.CallToolParams{Name: name, Arguments: args, Meta: meta})
		if err != nil {
			t.Fatal(name, err)
		}
		if reply.IsError == wantSuccess {
			t.Fatalf("%s success=%v expected=%v: %s", name, !reply.IsError, wantSuccess, resultMessage(reply))
		}
		return reply
	}
	control := func(action string, p app.ControlProof, wantSuccess bool) app.ControlProof {
		t.Helper()
		args := map[string]any{"action": action, "channel_id": saved.ID}
		if action != "status" {
			args["version"] = p.Version
			args["operation_id"] = p.OperationID
		}
		reply := call("terminal_control", args, app.ControlProof{}, wantSuccess)
		if !wantSuccess {
			return app.ControlProof{}
		}
		var body struct {
			Proof   app.ControlProof
			Control *app.ControlStatus
		}
		if err := decodeMCPContent("terminal_control", reply.StructuredContent, &body); err != nil || body.Proof.Version == "" || body.Control != nil {
			t.Fatal("invalid saved control proof", body, err)
		}
		return body.Proof
	}
	control("status", app.ControlProof{}, false)
	if err := store.SetWriteAllowed(identity.ID, true); err != nil {
		t.Fatal(err)
	}
	control("status", app.ControlProof{}, false)
	terminalRule.Write = map[string]string{identity.ID: config.CredentialGenerationTag(agent)}
	terminalRule.Read = nil
	savePermissions := func() {
		t.Helper()
		if err := config.Save(path, config.File{TerminalAccess: map[string]config.TerminalAccessRule{saved.ID: terminalRule}}); err != nil {
			t.Fatal(err)
		}
		if err := publishTerminal(operator); err != nil {
			t.Fatal(err)
		}
	}
	savePermissions()
	if err := read(); err == nil {
		t.Fatal("writer received terminal history")
	}
	if _, err := waitTransfer(); err == nil {
		t.Fatal("writer without read permission received a transfer result")
	}
	if err := callMCPTool(ctx, peer, "client_instance", monitor, &monitored); err == nil {
		t.Fatal("writer without read permission renewed explicit monitor")
	}
	var renewed struct{ Instance app.ClientInstance }
	if err := callMCPTool(ctx, peer, "client_instance", map[string]any{"action": "renew", "credential": registered.Credential}, &renewed); err != nil || len(renewed.Instance.Uses) != 0 {
		t.Fatal("withdrawn observer survived presence renewal", renewed, err)
	}
	idle := control("status", app.ControlProof{}, true)
	denied := call("terminal_exec", map[string]any{"session_id": "live-serial", "command": "pwd"}, idle, false)
	if !strings.Contains(resultMessage(denied), "managed command permission") {
		t.Fatal("unexpected command refusal", resultMessage(denied))
	}
	approve := func(effect, generation string) {
		t.Helper()
		_, err := a.ManageCollaborations(testManagementContext(t), store, app.CollaborationRequest{Action: "start", AgentID: identity.ID, ChannelID: saved.ID, Registration: generation, Effects: []string{"terminal." + effect}})
		if err != nil {
			t.Fatal(err)
		}
	}
	approve("write", gen)
	active := control("begin", idle, true)
	active = control("renew", active, true)
	write := map[string]any{"channel": saved.Name, "data": "x"}
	call("terminal_write", map[string]any{"channel": saved.Name, "session_id": "live-ssh", "data": "wrong"}, active, false)
	call("terminal_write", map[string]any{"channel_id": saved.ID, "SESSION_ID": "live-ssh", "data": "wrong"}, active, false)
	call("terminal_write", write, active, true)
	call("terminal_write", write, active, false)
	idle = control("status", app.ControlProof{}, true)
	lease := call("terminal_acquire_lease", map[string]any{"channel_id": saved.ID, "owner": "test-owner", "type": "terminal"}, idle, true)
	var held struct{ Control app.ControlProof }
	if err := decodeMCPContent("terminal_acquire_lease", lease.StructuredContent, &held); err != nil || held.Control.OperationID == "" {
		t.Fatal("missing lease proof", err)
	}
	for _, action := range []string{"begin", "renew", "end"} {
		control(action, held.Control, false)
	}
	call("terminal_renew_lease", map[string]any{"channel": saved.Name, "owner": "test-owner"}, held.Control, true)
	call("terminal_write_leased", map[string]any{"channel": saved.Name, "owner": "test-owner", "data": "y"}, held.Control, true)
	call("terminal_release_lease", map[string]any{"channel_id": saved.ID, "owner": "test-owner"}, held.Control, true)
	if got := string(serial.waitWrittenLength(t, 2)); got != "xy" {
		t.Fatal("unexpected stream bytes", got)
	}
	active = control("begin", control("status", app.ControlProof{}, true), true)
	oldIdle := control("end", active, true)
	terminalRule.Exec = terminalRule.Write
	terminalRule.Read = terminalRule.Write
	savePermissions()
	// Earlier raw writes left "xy" in the line editor. An admitted command
	// reaches the input safety check without submitting a command to the device.
	approve("exec", gen)
	pending := call("terminal_exec", map[string]any{"session_id": "live-serial", "command": "pwd"}, oldIdle, false)
	if !strings.Contains(resultMessage(pending), "unsubmitted") {
		t.Fatal("published command permission did not reach input check", resultMessage(pending))
	}
	terminalRule.Exec = nil
	savePermissions()
	oldIdle = control("status", app.ControlProof{}, true)
	denied = call("terminal_exec", map[string]any{"session_id": "live-serial", "command": "pwd"}, oldIdle, false)
	if !strings.Contains(resultMessage(denied), "managed command permission") {
		t.Fatal("withdrawn command permission", resultMessage(denied))
	}
	original, ref, ok := manager.RemoveWithReference("live-serial")
	if !ok {
		t.Fatal("missing original registration")
	}
	if err := manager.CloseRemoved(original, ref, "test"); err != nil {
		t.Fatal(err)
	}
	responder := &commandReplyTransport{attachTestTransport: newAttachTestTransport()}
	replacement, err := session.New("live-serial", responder)
	if err != nil {
		t.Fatal(err)
	}
	responder.board = replacement
	if err := manager.RegisterWithMetadata(replacement, session.SessionMetadata{Transport: "serial", Endpoint: saved.Endpoint}); err != nil {
		t.Fatal(err)
	}
	for _, info := range manager.ListInfo() {
		if info.ID == replacement.ID() {
			if err := a.BindSavedChannel(human, saved.ID, info.ID, info.Generation); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := publishTerminal(operator); err != nil {
		t.Fatal(err)
	}
	if freshProof := control("status", app.ControlProof{}, true); freshProof.Version == oldIdle.Version {
		t.Fatal("replacement inherited the old control proof")
	}
	control("begin", oldIdle, false)
	if _, err := waitTransfer(); err == nil || !strings.Contains(err.Error(), "registration changed") {
		t.Fatal("transfer cursor followed the Channel to a replacement", err)
	}
	if _, err := streamRead("terminal_wait", map[string]any{"channel": saved.Name, "registration_generation": gen, "cursor": 0, "timeout_ms": 100}); err == nil || !strings.Contains(err.Error(), "registration changed") {
		t.Fatal("cursor from a replaced Session was not rejected", err)
	}
	if _, err := view.ReadRecent(ctx, 1); err == nil {
		t.Fatal("saved attachment followed a replacement Session")
	}
	if _, err := streamRead("terminal_session_attach", map[string]any{"channel": saved.Name, "registration_generation": gen}); err == nil {
		t.Fatal("attach accepted a stale registration generation")
	}
	fresh, err := streamRead("terminal_read", map[string]any{"channel": saved.Name})
	if err != nil || fresh["registration_generation"] == nil || fresh["registration_generation"] == gen {
		t.Fatal("new snapshot lacks a fresh generation", fresh, err)
	}
	terminalRule.Exec, terminalRule.Write, terminalRule.Read = terminalRule.Write, nil, nil
	savePermissions()
	if err := read(); err == nil {
		t.Fatal("command-only Agent received terminal history")
	}
	control("status", app.ControlProof{}, false)
	sessionProof := func() app.ControlProof {
		t.Helper()
		status := call("terminal_control", map[string]any{"session_id": replacement.ID(), "action": "status"}, app.ControlProof{}, true)
		fields := status.StructuredContent.(map[string]any)["control"].(map[string]any)
		if len(fields) != 1 || fields["version"] == nil {
			t.Fatalf("business-only idle proof contains unexpected fields: %v", fields)
		}
		var current struct{ Control app.ControlProof }
		if err := decodeMCPContent("terminal_control", status.StructuredContent, &current); err != nil || current.Control.Version == "" {
			t.Fatal("missing Session control proof", err)
		}
		return current.Control
	}
	approve("exec", fresh["registration_generation"].(string))
	completed := call("terminal_exec", map[string]any{"session_id": replacement.ID(), "command": "pwd", "timeout_ms": 3000}, sessionProof(), true)
	var outcome struct {
		ExitCode *int `json:"exit_code"`
	}
	if err := decodeMCPContent("terminal_exec", completed.StructuredContent, &outcome); err != nil || outcome.ExitCode == nil || *outcome.ExitCode != 7 {
		t.Fatal("missing command completion", outcome, err)
	}
	boot := map[string]any{"session_id": replacement.ID(), "mode": "wait_reset", "countdown_pattern": "fixture countdown", "prompt_pattern": "fixture prompt", "boot_started_patterns": []string{"fixture started"}, "interrupt_data_hex": "20", "timeout_ms": 30}
	bootCode := func() string {
		t.Helper()
		reply := call("terminal_enter_uboot", boot, sessionProof(), false)
		var body struct{ Error struct{ Code string } }
		if err := decodeMCPContent("terminal_enter_uboot", reply.StructuredContent, &body); err != nil {
			t.Fatal(err)
		}
		return body.Error.Code
	}
	if code := bootCode(); code != "permission_denied" {
		t.Fatal("managed command grant allowed boot observation", code)
	}
	terminalRule.UBoot, terminalRule.Exec = terminalRule.Exec, nil
	savePermissions()
	if code := bootCode(); code != "timeout" {
		t.Fatal("boot-only registration could not wait for a reset", code)
	}
	boot["diagnostics"] = "capture"
	if code := bootCode(); code != "permission_denied" {
		t.Fatal("boot-only registration captured raw history", code)
	}
	delete(boot, "diagnostics")
	boot["mode"], boot["reboot_command"] = "reboot", "fixture"
	if code := bootCode(); code != "permission_denied" {
		t.Fatal("boot-only registration submitted a command", code)
	}
	lastProof := sessionProof()
	if err := config.Save(path, config.File{FileTransfer: config.FileTransfer{Root: "relative"}}); err != nil {
		t.Fatal(err)
	}
	if err := publishTerminal(operator); err != nil {
		t.Fatal(err)
	}
	if err := read(); err == nil || len(list()) != 1 {
		t.Fatal("existing MCP client retained the withdrawn observation", err)
	}
	statusDenial := func(id string) any {
		t.Helper()
		reply := call("terminal_control", map[string]any{"action": "status", "session_id": id}, app.ControlProof{}, false)
		return reply.StructuredContent
	}
	if hidden, absent := statusDenial(replacement.ID()), statusDenial("absent"); !reflect.DeepEqual(hidden, absent) {
		t.Fatalf("withdrawn Session differs from an absent target: %v, %v", hidden, absent)
	}
	if _, err := streamRead("terminal_read", map[string]any{"channel": saved.Name}); err == nil {
		t.Fatal("discoverable nickname bypassed withdrawal")
	}
	t.Setenv(httpAuthTokenEnvVar, agent)
	if err := runSavedAttach("--channel", saved.Name); err == nil {
		t.Fatal("discovery alone authorized a new attachment")
	}
	if err := reload(operator); err == nil || !strings.Contains(err.Error(), "validate") {
		t.Fatalf("invalid candidate: %v", err)
	}
	bridge := map[string]any{"session_id": replacement.ID(), "request_id": "fixture-rsp", "owner": "EXAMPLE-ONLY-BRIDGE-CONTROL-FIXTURE", "acknowledge_unverified_target": true, "listen_address": "127.0.0.1:0"}
	denied = call("debug_bridge_start", bridge, lastProof, false)
	var failure struct{ Error struct{ Code string } }
	if err := decodeMCPContent("debug_bridge_start", denied.StructuredContent, &failure); err != nil || failure.Error.Code != "permission_denied" {
		t.Fatal("missing RSP grant denial", failure, err)
	}
	terminalRule.RSP, terminalRule.UBoot = terminalRule.UBoot, nil
	savePermissions()
	managed := map[string]any{"session_id": replacement.ID(), "owner": bridge["owner"], "request_id": "fixture-managed", "elf": "/fixture/program"}
	for _, pid := range []int{0, 42} {
		managed["pid"] = pid
		refused := call("debug_start", managed, sessionProof(), false)
		var body struct {
			Error struct{ Code, Message string }
		}
		if err := decodeMCPContent("debug_start", refused.StructuredContent, &body); err != nil || body.Error.Code != "permission_denied" || !strings.Contains(body.Error.Message, "target-scoped debugging") {
			t.Fatal("external bridge grant reached local managed debugging", body, err)
		}
	}
	granted := call("debug_bridge_start", bridge, sessionProof(), true)
	var started app.BridgeStartResult
	if err := decodeMCPContent("debug_bridge_start", granted.StructuredContent, &started); err != nil || started.Connection == nil || started.Status.State != "listening" {
		t.Fatal("saved RSP permission did not admit the bridge", err)
	}
	terminalRule.RSP = nil
	savePermissions()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, live := manager.Reference(replacement.ID()); !live {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("executing Host did not close the withdrawn bridge")
		}
		time.Sleep(time.Millisecond)
	}
}

// commandReplyTransport acknowledges a submitted command on the replacement
// registration. The test never invokes a shell.
type commandReplyTransport struct {
	*attachTestTransport
	board session.Session
}

func (t *commandReplyTransport) Write(data []byte) (int, error) {
	chunk, err := t.board.ReadRecentEvents(8)
	if err != nil {
		return 0, err
	}
	for _, event := range chunk.Events {
		if event.Type == session.EventTerminalCommandStarted {
			id, _ := event.Metadata["command_id"].(string)
			if token, ok := strings.CutPrefix(id, "CMD-"); ok {
				t.emit([]byte("\x1e\x1f" + token + "\x1f\x1e" + "\x1d\x1c" + token + ":7\x1c\x1d"))
				return len(data), nil
			}
		}
	}
	return 0, errors.New("fixture received an unexpected write")
}

func TestChannelTerminalPublicationRejectsInvalidRequestsBeforeDispatch(t *testing.T) {
	handler := guiapi.NewHandler(nil)
	human := app.WithClientAccess(app.WithClientIdentity(t.Context(), session.ClientIdentity{ID: "operator", Kind: "user"}), app.ClientAccess{Manage: true})
	const valid = `{"channel_id":"CH-0123456789abcdef0123456789abcdef"}`
	for _, tc := range []struct {
		method, query, body, origin string
		status                      int
	}{
		{"GET", "", "", "", 405},
		{"POST", "?channel_id=other", valid, "", 400},
		{"POST", "", `{"channel_id":"alias"}`, "", 400},
		{"POST", "", valid + "{}", "", 400},
		{"POST", "", `{"channel_id":"CH-0123456789abcdef0123456789abcdef","read":{}}`, "", 400},
		{"POST", "", valid, "https://example.invalid", 403},
	} {
		req := httptest.NewRequest(tc.method, guiapi.ChannelTerminalAccessPath+tc.query, bytes.NewBufferString(tc.body)).WithContext(human)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != tc.status {
			t.Errorf("%+v: HTTP %d", tc, response.Code)
		}
	}
}

func TestFileReloadRejectsClientSuppliedConfiguration(t *testing.T) {
	handler := guiapi.NewHandler(nil) // these requests must be rejected before dispatch
	for _, tc := range []struct {
		method, query, body, origin string
		status                      int
	}{
		{"GET", "", "", "", 405},
		{"POST", "?config=other.toml", "", "", 400},
		{"POST", "?channel_id=", "", "", 400},
		{"POST", "?channel_id=nickname", "", "", 400},
		{"POST", "?channel_id=CH-0123456789abcdef0123456789abcdef&x=%ZZ", "", "", 400},
		{"POST", "?channel_id=CH-0123456789abcdef0123456789abcdef&channel_id=CH-0123456789abcdef0123456789abcdef", "", "", 400},
		{"POST", "", `{"file_transfer":{"root":"/"}}`, "", 400},
		{"POST", "", "", "https://example.invalid", 403},
	} {
		req := httptest.NewRequest(tc.method, guiapi.FileTransferReloadPath+tc.query, bytes.NewBufferString(tc.body))
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("%+v: HTTP %d", tc, w.Code)
		}
	}
	w := httptest.NewRecorder()
	guiapi.NewSSHHostHandler(nil).ServeHTTP(w, httptest.NewRequest("POST", guiapi.FileTransferReloadPath, nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("foreground SSH Host exposed reload: HTTP %d", w.Code)
	}
}
