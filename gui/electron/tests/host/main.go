// Command host runs a disposable loopback MCP Host for Electron integration tests.
// It composes the real Application, Session, Channel, and MCP layers with an
// in-memory echo endpoint; it never discovers hardware or loads user credentials.
package main

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/command"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/channel"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
	"github.com/akira-init1/ChannelTerm/internal/mcp"
	"github.com/akira-init1/ChannelTerm/internal/mcp/terminal"
)

// echoSession transfers one established in-memory stream to a real Session.
func echoSession(id string, conn net.Conn, options ...session.Option) (*session.Core, error) {
	stream, err := channel.NewStream(conn)
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	core, err := session.New(id, stream, options...)
	if err != nil {
		return nil, errors.Join(err, stream.Close())
	}
	return core, nil
}

const fixtureAgentID = "CL-abcdef0123456789abcdef0123456789"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	token := os.Getenv("CHANNELTERM_HTTP_AUTH_TOKEN")
	if token == "" {
		return fmt.Errorf("test Host requires an explicit disposable token")
	}
	configDirectory, err := os.MkdirTemp("", "channelterm-profile-fixture-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(configDirectory)
	discovery, err := newFixtureDevices(configDirectory)
	if err != nil {
		return err
	}
	defer discovery.registry.Close()
	manager := session.NewManager()
	defer manager.Close()
	idle := app.IdlePolicy{}
	if os.Getenv("CHANNELTERM_FIXTURE_IDLE_TEST") == "1" {
		idle = app.IdlePolicy{ReleaseOnDetach: true, SessionTimeout: time.Second, ExitTimeout: app.DesktopIdleExitTimeout, Origin: "desktop"}
	}
	catalog := config.ChannelCatalog{Path: filepath.Join(configDirectory, "channels.json")}
	store := config.ClientStore{Path: filepath.Join(configDirectory, "auth", "agents.json")}
	ordinaryPath := filepath.Join(configDirectory, "config.toml")
	settingsPath := filepath.Join(configDirectory, "host-policy.toml")
	executor := ""
	if os.Getenv("CHANNELTERM_FIXTURE_EXECUTOR") == "1" {
		// Use the production identity check and OS reservation even in this
		// fixture. An ordinary desktop fixture has no durable authority.
		if err := os.Setenv(config.HostConfigDirectoryEnv, filepath.Dir(store.Path)); err != nil {
			return err
		}
		store, err = config.DefaultClientStore()
		if err != nil {
			return err
		}
		manifest, err := os.ReadFile(filepath.Join(filepath.Dir(store.Path), "http-host.json"))
		var identity struct {
			ID string `json:"host_id"`
		}
		if err != nil || json.Unmarshal(manifest, &identity) != nil {
			return errors.New("invalid fixture identity")
		}
		executor = identity.ID
		catalog.Path = filepath.Join(configDirectory, "catalog", "channels.json")
		settingsPath = filepath.Join(configDirectory, "settings", "host-policy.toml")
		for _, path := range []string{settingsPath, catalog.Path} {
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
		}
		release, err := store.ClaimExecutor(executor, catalog, settingsPath)
		if err != nil {
			return err
		}
		defer release()
	}
	records := config.TaskInterruptions{Directory: filepath.Join(configDirectory, "transfer-interruptions-v1")}
	application, err := app.New(app.Dependencies{Manager: manager, TaskInterruptions: records, Catalog: catalog, ConfigPath: settingsPath, ExecutorID: executor,
		Devices: discovery.registry, LoginClients: store,
		Idle: idle,
		ListSerialPorts: func() ([]serialtransport.Port, error) {
			return []serialtransport.Port{
				{Name: "COM-FIXTURE", DeviceMetadata: serialtransport.DeviceMetadata{Product: "USB-SERIAL CH340"}},
				{Name: "COM-MOVED"},
			}, nil
		},
		Serial: app.SerialDependencies{
			ConfigPath: func() (string, error) { return ordinaryPath, nil },
			OpenSession: func(_ context.Context, id string, c serialtransport.Config) (session.Session, error) {
				if err := discovery.opening(); err != nil {
					return nil, err
				}
				if c.Port != "COM-FIXTURE" && c.Port != "COM-MOVED" && c.Port != "COM8" && c.Port != "COM9" {
					return nil, fmt.Errorf("fixture port unavailable")
				}
				local, remote := net.Pipe()
				go func() {
					defer remote.Close()
					_, _ = remote.Write([]byte("Serial fixture ready\r\n"))
					_, _ = io.Copy(remote, remote)
				}()
				core, err := echoSession(id, local)
				if err != nil {
					return nil, err
				}
				return core, nil
			},
		},
	})
	if err != nil {
		return err
	}
	local, remote := net.Pipe()
	defer remote.Close()
	core, err := echoSession("electron-fixture", local, session.WithReceiveBufferCapacity(1024))
	if err != nil {
		return err
	}
	if err := manager.RegisterWithMetadata(core, session.SessionMetadata{Transport: "serial", Endpoint: "in-memory", Label: "Isolated echo"}); err != nil {
		return err
	}
	var output sync.Mutex
	writeOutput := func(data []byte) {
		output.Lock()
		defer output.Unlock()
		_, _ = remote.Write(data)
	}
	go func() {
		writeOutput([]byte("ChannelTerm isolated Host ready\r\nfixture> "))
		buffer := make([]byte, 65536)
		for {
			n, err := remote.Read(buffer)
			if n > 0 {
				writeOutput(buffer[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	registry := tool.NewRegistry()
	registered, err := terminal.NewTools(application)
	if err != nil {
		return err
	}
	for _, current := range registered {
		if err := registry.Register(current); err != nil {
			return err
		}
	}
	handler, err := mcp.NewStreamableHTTPHandler(registry, "electron-fixture")
	if err != nil {
		return err
	}
	address := "127.0.0.1:0"
	startupControl := os.Getenv("CHANNELTERM_FIXTURE_STARTUP_CONTROL")
	if startupControl != "" {
		// Exercise the companion's actual CLI arguments using the disposable
		// bundle's loopback port; never bind a default or non-loopback socket.
		if len(os.Args) != 10 || os.Args[4] != "--listen" || !strings.HasPrefix(os.Args[5], "127.0.0.1:") {
			return errors.New("expected a loopback companion listener")
		}
		address = os.Args[5]
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	sshPort, trust, stopSSH, err := startSSHFixture()
	if err != nil {
		_ = listener.Close()
		return err
	}
	defer stopSSH()
	sshHandler := guiapi.NewHandler(application)
	localFiles := command.NewLocalSSHFileHandler(application)
	credentials := application.HostCredentials(store)
	agents := guiapi.AgentHandler(credentials)
	activityTracker := app.NewAgentActivityTracker()
	agentActivity := guiapi.AgentActivityHandler(store, activityTracker, application.ListFileTransfers)
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity := session.ClientIdentity{ID: "CL-fixture", Name: "Fixture user", Kind: "user"}
		manage, write := true, true
		scheme := "Bearer "
		if r.URL.Path == "/operator/mcp" {
			scheme = "ChannelTerm-Operator "
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(scheme+token)) != 1 {
			agent := os.Getenv("CHANNELTERM_FIXTURE_AGENT")
			if agent != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+agent)) == 1 {
				identity = session.ClientIdentity{ID: fixtureAgentID, Name: "Fixture agent", Kind: "agent"}
			} else {
				key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
				verified, release, err := credentials.Authenticate(r.Context(), key)
				if !ok || err != nil || verified == nil {
					if release != nil {
						release()
					}
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				defer release()
				identity = app.ClientIdentityFromContext(verified)
				if identity.Kind != "agent" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				write = app.CheckClientAccess(verified, app.ClientWrite) == nil
				r = r.WithContext(verified)
			}
			manage = false
		}
		ctx := app.WithClientIdentity(r.Context(), identity)
		_, verifiedToken, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		ctx = app.WithCredentialGeneration(ctx, config.CredentialGenerationTag(verifiedToken))
		r = r.WithContext(app.WithClientAccess(ctx, app.ClientAccess{Write: write, Manage: manage}))
		if r.URL.Path == command.LocalSSHFilePath {
			localFiles.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == guiapi.AgentsPath {
			agents.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == guiapi.ValvePath {
			guiapi.ValveHandler(application).ServeHTTP(w, r)
			return
		}
		if r.URL.Path == guiapi.CollaborationPath {
			guiapi.CollaborationHandler(application, store).ServeHTTP(w, r)
			return
		}
		if r.URL.Path == guiapi.AgentActivityPath {
			agentActivity.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == guiapi.BusinessGrantsPath || r.URL.Path == guiapi.ChannelLoginPolicyPath || r.URL.Path == guiapi.ChannelBindingPath || r.URL.Path == guiapi.ReleasePath || r.URL.Path == guiapi.SSHPath || r.URL.Path == guiapi.SSHConfirmPath || r.URL.Path == guiapi.SerialProfilesPath || r.URL.Path == guiapi.ResizePath || r.URL.Path == guiapi.BackgroundPath {
			sshHandler.ServeHTTP(w, r)
			return
		}
		if (r.URL.Path == "/mcp" && manage) || (r.URL.Path == "/operator/mcp" && !manage) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.URL.Path != "/mcp" && r.URL.Path != "/operator/mcp" {
			http.NotFound(w, r)
			return
		}
		handler.ServeHTTP(w, r.WithContext(app.WithAgentActivityTracker(r.Context(), activityTracker)))
	})}
	defer server.Close()
	go func() { _ = server.Serve(listener) }()
	// Detached startup tests use a private file for cleanup because product Hosts
	// intentionally survive GUI exit. The deadline prevents orphaned test processes.
	if startupControl != "" {
		if err := os.WriteFile(startupControl+".ready", []byte(fmt.Sprint(os.Getpid())), 0600); err != nil {
			return err
		}
		deadline := time.Now().Add(2 * time.Minute)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(startupControl); err == nil {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
		return nil
	}
	encoder := json.NewEncoder(os.Stdout)
	if err := encoder.Encode(map[string]string{"endpoint": "http://" + listener.Addr().String() + "/mcp", "ssh_port": sshPort, "known_hosts": trust, "task_records": records.Directory}); err != nil {
		return err
	}
	// Test controls travel over the fixture's private stdin, not a product API.
	var transferID string
	scanner := bufio.NewScanner(os.Stdin)
	operator := app.WithLocalOperator(context.Background())
	for scanner.Scan() {
		var command struct {
			Action string `json:"action"`
			Data   string `json:"data"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &command); err != nil {
			return err
		}
		var actionErr error
		data := ""
		switch command.Action {
		case "grant-session-access":
			var target struct{ ID, Generation, Operation, ClientID string }
			if actionErr = json.Unmarshal([]byte(command.Data), &target); actionErr != nil {
				break
			}
			var issuance string
			if target.ClientID == "" && os.Getenv("CHANNELTERM_FIXTURE_AGENT") != "" {
				target.ClientID = fixtureAgentID
				issuance = config.CredentialGenerationTag(os.Getenv("CHANNELTERM_FIXTURE_AGENT"))
			} else {
				issuance, actionErr = store.GrantReference(target.ClientID)
			}
			if actionErr == nil {
				human := app.WithClientIdentity(operator, session.ClientIdentity{ID: "CL-fixture", Kind: "user"})
				actionErr = application.SetTemporaryTerminalAccess(app.WithClientAccess(human, app.ClientAccess{Manage: true}), target.ID, target.Generation, target.Operation, target.ClientID, issuance)
			}
		case "save-channel":
			var saved config.SavedChannel
			saved, actionErr = catalog.Create(operator, command.Data, "serial", "in-memory", 0)
			data = saved.ID
		case "save-pinned-ssh":
			var saved config.SavedChannel
			saved, actionErr = catalog.Create(operator, command.Data, "ssh", "fixture@127.0.0.1", 22)
			if actionErr == nil {
				actionErr = catalog.PinSSHHostKey(operator, saved.ID, "SHA256:"+strings.Repeat("A", 43))
			}
			data = saved.ID
		case "remove-channel":
			actionErr = catalog.Remove(operator, command.Data)
		case "catalog-file-access":
			settings := config.FileTransfer{Root: configDirectory}
			switch command.Data {
			case "send":
				ref, _ := manager.Reference(core.ID())
				generation, _ := manager.RegistrationIdentity(core.ID(), ref)
				settings.LiveSessions = map[string]config.LiveFilePolicy{core.ID(): {
					RegistrationGeneration: generation,
					Allow:                  []config.FilePermission{{ClientID: "CL-fixture", CredentialGeneration: config.CredentialGenerationTag(token), Protocol: "serial", Direction: "send"}},
				}}
			case "revoke":
			default:
				actionErr = fmt.Errorf("unknown fixture permission")
			}
			if actionErr == nil {
				actionErr = config.Save(settingsPath, config.File{FileTransfer: settings})
			}
			if actionErr == nil {
				admin := app.WithClientIdentity(operator, session.ClientIdentity{ID: "CL-fixture", Kind: "user"})
				actionErr = application.ImportFileGrants(app.WithClientAccess(admin, app.ClientAccess{Manage: true}))
			}
		case "devices":
			actionErr = discovery.configure(command.Data)
		case "device-open-reason":
			discovery.mu.Lock()
			discovery.openReason = command.Data
			discovery.mu.Unlock()
		case "device-open-count":
			discovery.mu.Lock()
			data = fmt.Sprint(discovery.opens)
			discovery.mu.Unlock()
		case "sweep-idle":
			var exit bool
			exit, actionErr = application.SweepIdle(context.Background())
			data = fmt.Sprint(exit)
		case "agent-input":
			_, actionErr = application.WriteSession(operator, core.ID(), session.WriteRequest{Actor: session.ActorAgent, Data: []byte(command.Data)})
		case "debug-overview":
			// Explicit fixture registration exercises the real Application snapshot.
			ctx := app.WithClientIdentity(context.Background(), session.ClientIdentity{ID: "CL-fixture", Name: "Fixture executor", Kind: "user"})
			ctx = app.WithCredentialGeneration(ctx, config.CredentialGenerationTag("fixture-debug-reporter"))
			ctx = app.WithClientAccess(ctx, app.ClientAccess{Write: true})
			registered, err := application.RegisterDebugObservation(ctx, app.DebugRegistration{Owner: strings.Repeat("fixture-owner", 3), RequestID: "overview", Name: "Network fixture", Mode: "ssh_tunnel", Executor: "mi", SessionID: core.ID(), Ports: []app.DebugPort{{Role: "ssh", Configured: "host.example:2222"}, {Role: "target", Configured: "127.0.0.1:2345"}, {Role: "local_forward", Configured: "127.0.0.1:0"}}})
			actionErr = err
			if err == nil {
				_, actionErr = application.ReportDebugObservation(ctx, app.DebugObservationReport{ID: registered.ID, Owner: strings.Repeat("fixture-owner", 3), Sequence: 1, Connection: "connected", TunnelState: "connected", MI: `*stopped,reason="breakpoint-hit"`, Ports: []app.DebugPort{{Role: "ssh", Address: "192.0.2.10:2222"}, {Role: "local_forward", Address: "127.0.0.1:43210"}, {Role: "target", Address: "127.0.0.1:2345"}}})
			}
		case "debug-report":
			// Test-only injection exercises presentation, not debug authorization.
			core.PublishEvent(session.Event{Type: session.EventType("DEBUG_CLIENT_REPORT"), Actor: string(session.ActorAgent), Metadata: map[string]any{"text": command.Data, "complete_audit": false}})
		case "transfer-start":
			var lease app.SessionLease
			lease, actionErr = application.AcquireLease(operator, core.ID(), "fixture-file-owner", app.LeaseTypeFileTransfer)
			if actionErr == nil {
				transferID = lease.TransferID
				metadata := map[string]any{"direction": "send", "source_path": "fixture.bin", "requested_path": "/tmp/fixture.bin", "total": 1024, "sent": 512, "percent": 50, "speed": 256}
				actionErr = application.ReportFileTransferEvent(operator, core.ID(), "fixture-file-owner", transferID, session.EventFileTransferStarted, "user", metadata)
				if actionErr == nil {
					actionErr = application.ReportFileTransferEvent(operator, core.ID(), "fixture-file-owner", transferID, session.EventFileTransferProgress, "user", metadata)
				}
				writeOutput([]byte("BINARY-PROTOCOL-MUST-NOT-RENDER"))
			}
		case "transfer-finish":
			actionErr = application.ReportFileTransferEvent(operator, core.ID(), "fixture-file-owner", transferID, session.EventFileTransferCompleted, "user", map[string]any{"direction": "send", "source_path": "fixture.bin", "requested_path": "/tmp/fixture.bin", "resolved_path": "/tmp/fixture.bin", "renamed": false, "total": 1024, "sent": 1024, "percent": 100, "sha256": strings.Repeat("a", 64)})
			if actionErr == nil {
				actionErr = application.ReleaseLease(operator, core.ID(), "fixture-file-owner")
			}
			writeOutput([]byte("transfer-finished\r\n"))
		case "transfer-cancel":
			checkpointCtx, cancel := context.WithTimeout(operator, time.Second)
			var action app.FileTransferControlAction
			action, actionErr = application.FileTransferCheckpoint(checkpointCtx, core.ID(), "fixture-file-owner")
			cancel()
			if actionErr == nil && action != app.FileTransferCancel {
				actionErr = fmt.Errorf("expected confirmed cancellation, got %q", action)
			}
			if actionErr == nil {
				actionErr = application.ReleaseLease(operator, core.ID(), "fixture-file-owner")
			}
		case "lease":
			_, actionErr = application.AcquireLease(operator, core.ID(), "fixture-owner", app.LeaseTypeTerminal)
		case "release":
			actionErr = application.ReleaseLease(operator, core.ID(), "fixture-owner")
		case "flood":
			writeOutput([]byte(strings.Repeat("x", 4096) + "\r\nretained-after-overwrite\r\n"))
		case "output":
			writeOutput([]byte(command.Data))
		case "close":
			actionErr = core.Close()
		case "register-successor":
			// Reuse the public ID with a fresh stream after the test closes the original registration.
			local, peer := net.Pipe()
			replacement, err := echoSession(core.ID(), local)
			if err == nil {
				err = manager.RegisterWithMetadata(replacement, session.SessionMetadata{Transport: "serial", Endpoint: "in-memory", Label: "Successor"})
			}
			if err != nil {
				_ = local.Close()
				_ = peer.Close()
				actionErr = err
				break
			}
			go func() {
				defer peer.Close()
				_, _ = io.Copy(peer, peer)
			}()
		case "stop":
			return nil
		default:
			actionErr = fmt.Errorf("unknown fixture action")
		}
		message := ""
		if actionErr != nil {
			message = actionErr.Error()
		}
		if err := encoder.Encode(map[string]any{"action": command.Action, "error": message, "data": data}); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil && err != io.EOF {
		return err
	}
	return nil
}
