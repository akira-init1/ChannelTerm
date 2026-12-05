package terminal

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/connectionpolicy"
	"github.com/akira-init1/ChannelTerm/internal/core/device"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

// TestToolAssemblySeparatesSerialAndSessionOperations verifies that endpoint
// opening remains distinct from transport-neutral Session operations.
func TestToolAssemblySeparatesSerialAndSessionOperations(t *testing.T) {
	application, err := app.New(app.Dependencies{Manager: session.NewManager()})
	if err != nil {
		t.Fatalf("app.New() error = %v", err)
	}
	toolNames := func(tools []tool.Tool) []string {
		names := make([]string, 0, len(tools))
		for _, registered := range tools {
			names = append(names, registered.Name())
		}
		return names
	}

	serialNames := toolNames(serialToolsForApplication(application))
	if !reflect.DeepEqual(serialNames, []string{"terminal_open_serial", "terminal_list_serial_ports"}) {
		t.Fatalf("serial tool names = %v, want only serial endpoint operations", serialNames)
	}
	sessionNames := toolNames(sessionToolsForApplication(application))
	for _, name := range []string{"terminal_list_sessions", "terminal_read", "terminal_write", "terminal_close"} {
		if !slices.Contains(sessionNames, name) {
			t.Errorf("Session tool names %v do not contain %q", sessionNames, name)
		}
	}
	for _, name := range serialNames {
		if slices.Contains(sessionNames, name) {
			t.Errorf("Session tool names unexpectedly contain serial operation %q", name)
		}
	}
}

// TestSessionToolSchemasUseTransportNeutralSessionIDDescription verifies that
// shared tool schemas do not imply that only serial opens produce Sessions.
func TestSessionToolSchemasUseTransportNeutralSessionIDDescription(t *testing.T) {
	application, err := app.New(app.Dependencies{Manager: session.NewManager()})
	if err != nil {
		t.Fatalf("app.New() error = %v", err)
	}
	checked := 0
	for _, candidate := range sessionToolsForApplication(application) {
		property, ok := candidate.InputSchema().Properties["session_id"]
		if !ok {
			continue
		}
		checked++
		if property.Description != activeSessionIDDescription {
			t.Errorf("%s session_id description = %q, want %q", candidate.Name(), property.Description, activeSessionIDDescription)
		}
	}
	if checked == 0 {
		t.Fatal("no Session-addressed tool schemas were checked")
	}
}

func TestOpenSerialCreatesRegisteredSessionAndReturnsID(t *testing.T) {
	manager := session.NewManager()
	var gotConfig serialtransport.Config
	var created *fakeSession
	tools := newTestTools(t, manager, config.SerialSnapshot{Profiles: config.ProfileList[config.SerialConnection]{Connections: []config.SerialConnection{{ProfileHeader: config.ProfileHeader{ID: "CP-serial-0123456789abcdef0123456789abcdef", Name: "board"}, Port: "COM7", SerialSettings: config.SerialSettings{BaudRate: new(57600), DataBits: new(7), Parity: new("even"), StopBits: new("2"), Wake: new(true)}}}}}, func(ctx context.Context, id string, serialConfig serialtransport.Config) (session.Session, error) {
		gotConfig = serialConfig
		created = newFakeSession(id)
		return created, created.Connect(ctx)
	})

	result, err := callTool(tools, "terminal_open_serial", app.WithLocalOperator(t.Context()), `{"profile":"board","label":"imx6ull-left"}`)
	if err != nil {
		t.Fatalf("terminal_open_serial error = %v", err)
	}
	if got := result["session_id"]; got != "session-1" {
		t.Errorf("session_id = %v, want session-1", got)
	}
	if got := result["session_ref"]; got != "SER-1" {
		t.Errorf("session_ref = %v, want SER-1", got)
	}
	if _, ok := manager.Get("session-1"); !ok {
		t.Error("open_serial did not register the created session")
	}
	infos := manager.ListInfo()
	if len(infos) != 1 || config.ProfileOrigin(infos[0].Metadata.ProfileOrigin).ID() != "CP-serial-0123456789abcdef0123456789abcdef" || !config.ProfileOrigin(infos[0].Metadata.ProfileOrigin).Valid("serial") || infos[0].Metadata != (session.SessionMetadata{ProfileOrigin: infos[0].Metadata.ProfileOrigin, Transport: "serial", Endpoint: "COM7", Label: "imx6ull-left", Reference: "SER-1"}) {
		t.Errorf("Session metadata = %#v, want serial COM7 with label", infos)
	}
	if !created.connected {
		t.Error("open_serial did not connect the created session")
	}
	if gotConfig != (serialtransport.Config{Port: "COM7", BaudRate: 57600, DataBits: 7, Parity: serialtransport.ParityEven, StopBits: serialtransport.StopBitsTwo, FlowControl: serialtransport.FlowControlNone}) {
		t.Errorf("serial config = %+v, want resolved profile settings", gotConfig)
	}
	if got := string(created.writtenData()); got != "\r" {
		t.Errorf("wake data = %q, want carriage return", got)
	}
	if got := created.writeActors(); !reflect.DeepEqual(got, []session.Actor{session.ActorSystem}) {
		t.Errorf("wake actors = %v, want [system]", got)
	}
}

func TestOpenSerialReusesActiveSessionForSameEndpoint(t *testing.T) {
	manager := session.NewManager()
	created := 0
	tools := newTestTools(t, manager, config.SerialSnapshot{}, func(ctx context.Context, id string, c serialtransport.Config) (session.Session, error) {
		created++
		return openFakeSerialSession(ctx, id, c)
	})
	first, err := callTool(tools, "terminal_open_serial", app.WithLocalOperator(t.Context()), `{"port":"COM8","label":"first"}`)
	if err != nil {
		t.Fatalf("first terminal_open_serial error = %v", err)
	}
	second, err := callTool(tools, "terminal_open_serial", app.WithLocalOperator(t.Context()), `{"port":"COM8","label":"second"}`)
	if err != nil {
		t.Fatalf("second terminal_open_serial error = %v", err)
	}
	if created != 1 {
		t.Errorf("created sessions = %d, want 1", created)
	}
	if first["session_id"] != second["session_id"] || first["session_ref"] != second["session_ref"] {
		t.Errorf("open results = %#v and %#v, want one shared session", first, second)
	}
	if got, ok := second["reused"].(bool); !ok || !got {
		t.Errorf("second reused = %#v, want true", second["reused"])
	}
	infos := manager.ListInfo()
	if len(infos) != 1 || infos[0].Metadata.Label != "first" {
		t.Errorf("Session metadata = %#v, want original shared Session", infos)
	}
}

func TestOpenSerialSavesResolvedProfileBeforeOpening(t *testing.T) {
	manager := session.NewManager()
	path := filepath.Join(t.TempDir(), "serial.toml")
	tools := newTestApplicationTools(t, app.Dependencies{
		Manager: manager,
		Serial: app.SerialDependencies{
			ConfigPath:   func() (string, error) { return path, nil },
			LoadConfig:   config.ReadSerialSnapshot,
			OpenSession:  openFakeSerialSession,
			NewSessionID: func() (string, error) { return "saved-session", nil },
		},
		ListSerialPorts: func() ([]serialtransport.Port, error) { return nil, nil },
	})
	if _, err := callTool(tools, "terminal_open_serial", app.WithLocalOperator(t.Context()), `{"port":"COM8","baud":921600,"save":"board"}`); err != nil {
		t.Fatalf("terminal_open_serial error = %v", err)
	}
	file, err := config.ReadSerialSnapshot(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	profile, err := file.Resolve("", config.SerialOverrides{})
	if err != nil || profile.Port != "COM8" || profile.BaudRate != 921600 || file.Profiles.DefaultID == "" {
		t.Errorf("saved config = %#v, want board profile and default", file)
	}
}

func TestOpenSerialAppliesExplicitProfileOverrides(t *testing.T) {
	manager := session.NewManager()
	var gotConfig serialtransport.Config
	var created *fakeSession
	tools := newTestTools(t, manager, config.SerialSnapshot{Profiles: config.ProfileList[config.SerialConnection]{Connections: []config.SerialConnection{{ProfileHeader: config.ProfileHeader{ID: "CP-serial-0123456789abcdef0123456789abcdef", Name: "board"}, Port: "COM7", SerialSettings: config.SerialSettings{BaudRate: new(57600), DataBits: new(7), Parity: new("even"), StopBits: new("2"), Wake: new(true)}}}}}, func(ctx context.Context, id string, serialConfig serialtransport.Config) (session.Session, error) {
		gotConfig = serialConfig
		created = newFakeSession(id)
		return created, created.Connect(ctx)
	})

	_, err := callTool(tools, "terminal_open_serial", app.WithLocalOperator(t.Context()), `{"profile":"board","port":"COM7","baud":115200,"data_bits":8,"parity":"none","stop_bits":"1","flow_control":"hardware","wake":false}`)
	if err != nil {
		t.Fatalf("terminal_open_serial error = %v", err)
	}
	if gotConfig != (serialtransport.Config{Port: "COM7", BaudRate: 115200, DataBits: 8, Parity: serialtransport.ParityNone, StopBits: serialtransport.StopBitsOne, FlowControl: serialtransport.FlowControlHardware}) {
		t.Errorf("serial config = %+v, want explicit override settings", gotConfig)
	}
	if got := created.writtenData(); len(got) != 0 {
		t.Errorf("wake data = %q, want no data after wake=false override", got)
	}
	infos := manager.ListInfo()
	if len(infos) != 1 || config.ProfileOrigin(infos[0].Metadata.ProfileOrigin).ID() != "CP-serial-0123456789abcdef0123456789abcdef" || !config.ProfileOrigin(infos[0].Metadata.ProfileOrigin).Valid("serial") || infos[0].Metadata != (session.SessionMetadata{ProfileOrigin: infos[0].Metadata.ProfileOrigin, Transport: "serial", Endpoint: "COM7", Label: "", Reference: "SER-1"}) {
		t.Errorf("Session metadata = %#v, want serial COM9 with stable empty label", infos)
	}
}

func TestOpenSerialBindsMetadataToEachSession(t *testing.T) {
	manager := session.NewManager()
	ids := []string{"session-a", "session-b"}
	tools := newTestApplicationTools(t, app.Dependencies{
		Manager: manager,
		Serial: app.SerialDependencies{
			ConfigPath:  func() (string, error) { return "test.toml", nil },
			LoadConfig:  func(string) (config.SerialSnapshot, error) { return config.SerialSnapshot{}, nil },
			OpenSession: openFakeSerialSession,
			NewSessionID: func() (string, error) {
				id := ids[0]
				ids = ids[1:]
				return id, nil
			},
		},
		ListSerialPorts: func() ([]serialtransport.Port, error) { return nil, nil },
	})
	for _, input := range []string{
		`{"port":"COM8","label":"imx6ull-left"}`,
		`{"port":"COM6","label":"zynq-debug"}`,
	} {
		if _, err := callTool(tools, "terminal_open_serial", app.WithLocalOperator(t.Context()), input); err != nil {
			t.Fatalf("terminal_open_serial(%s) error = %v", input, err)
		}
	}

	result, err := callTool(tools, "terminal_list_sessions", context.Background(), `{}`)
	if err != nil {
		t.Fatalf("terminal_list_sessions error = %v", err)
	}
	sessions := result["sessions"].([]sessionSummary)
	left, _ := manager.RegistrationIdentity("session-a", "SER-1")
	right, _ := manager.RegistrationIdentity("session-b", "SER-2")
	if left == "" || right == "" || left == right {
		t.Fatal("expected independent live registrations")
	}
	want := []sessionSummary{
		{SerialWire: "115200/8/none/1/none", Binding: &app.SessionChannelBinding{}, ID: "session-a", Generation: left, Reference: "SER-1", Transport: "serial", Endpoint: "COM8", Label: "imx6ull-left", State: "open"},
		{SerialWire: "115200/8/none/1/none", Binding: &app.SessionChannelBinding{}, ID: "session-b", Generation: right, Reference: "SER-2", Transport: "serial", Endpoint: "COM6", Label: "zynq-debug", State: "open"},
	}
	for i := range sessions {
		if sessions[i].Control == nil || sessions[i].Control.State != "idle" || sessions[i].Control.Version == "" {
			t.Fatal("missing default control", sessions[i])
		}
		sessions[i].Control = nil // The metadata comparison below excludes random control versions.
	}
	if !reflect.DeepEqual(sessions, want) {
		t.Errorf("sessions = %#v, want %#v", sessions, want)
	}
}

func TestConnectionDecisionReturnsPolicyActionsWithoutCreatingSessions(t *testing.T) {
	for _, tt := range []struct {
		name   string
		policy connectionpolicy.Policy
		want   string
	}{
		{name: "ask", policy: connectionpolicy.PolicyAsk, want: "ask"},
		{name: "auto", policy: connectionpolicy.PolicyAuto, want: "connect"},
		{name: "deny", policy: connectionpolicy.PolicyDeny, want: "deny"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			manager := session.NewManager()
			devices := newPresentDeviceRegistry(t, "COM6")
			tools := newTestApplicationTools(t, app.Dependencies{Manager: manager, Devices: devices, Policy: tt.policy})
			result, err := callTool(tools, "terminal_get_connection_decision", context.Background(), `{"transport":"serial","endpoint":"COM6"}`)
			if err != nil {
				t.Fatalf("terminal_get_connection_decision error = %v", err)
			}
			if result["present"] != true || result["connected"] != false || result["policy"] != string(tt.policy) || result["action"] != tt.want {
				t.Errorf("decision = %#v, want present unconnected %s action", result, tt.want)
			}
			if sessions := manager.ListInfo(); len(sessions) != 0 {
				t.Errorf("decision created sessions = %#v, want none", sessions)
			}
		})
	}
}

func TestConnectionDecisionUsesExactActiveSessionMetadata(t *testing.T) {
	manager := session.NewManager()
	active := newFakeSession("session-b")
	if err := active.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	failed := newFakeSession("session-a")
	failed.mu.Lock()
	failed.state = session.StateFailed
	failed.mu.Unlock()
	for _, entry := range []struct {
		terminal *fakeSession
		endpoint string
	}{
		{terminal: active, endpoint: "COM8"},
		{terminal: failed, endpoint: "COM6"},
	} {
		if err := manager.RegisterWithMetadata(entry.terminal, session.SessionMetadata{Transport: "serial", Endpoint: entry.endpoint, Label: "display-only"}); err != nil {
			t.Fatalf("RegisterWithMetadata(%q) error = %v", entry.endpoint, err)
		}
	}
	devices := newPresentDeviceRegistry(t, "COM6", "COM8")
	tools := newTestApplicationTools(t, app.Dependencies{Manager: manager, Devices: devices, Policy: connectionpolicy.PolicyAsk})
	for _, tt := range []struct {
		endpoint      string
		wantConnected bool
		wantAction    string
		wantReason    string
	}{
		{endpoint: "COM8", wantConnected: true, wantAction: "none", wantReason: "already_connected"},
		{endpoint: "COM6", wantConnected: false, wantAction: "ask"},
	} {
		result, err := callTool(tools, "terminal_get_connection_decision", context.Background(), `{"transport":"serial","endpoint":"`+tt.endpoint+`"}`)
		if err != nil {
			t.Fatalf("terminal_get_connection_decision(%s) error = %v", tt.endpoint, err)
		}
		reason, _ := result["reason"].(string)
		if result["connected"] != tt.wantConnected || result["action"] != tt.wantAction || reason != tt.wantReason {
			t.Errorf("decision for %s = %#v, want connected=%t action=%q reason=%q", tt.endpoint, result, tt.wantConnected, tt.wantAction, tt.wantReason)
		}
		if tt.wantConnected && result["session_ref"] != "SER-1" {
			t.Errorf("connected decision = %#v, want session_ref SER-1", result)
		}
	}
}

func TestConnectionDecisionReturnsNoneForMissingDeviceAndDenyDoesNotBlockManualOpen(t *testing.T) {
	manager := session.NewManager()
	devices := newPresentDeviceRegistry(t, "COM6")
	tools := newTestApplicationTools(t, app.Dependencies{
		Manager: manager,
		Devices: devices,
		Policy:  connectionpolicy.PolicyDeny,
		Serial: app.SerialDependencies{
			ConfigPath:  func() (string, error) { return "test.toml", nil },
			LoadConfig:  func(string) (config.SerialSnapshot, error) { return config.SerialSnapshot{}, nil },
			OpenSession: openFakeSerialSession,
		},
	})
	missing, err := callTool(tools, "terminal_get_connection_decision", context.Background(), `{"transport":"serial","endpoint":"COM8"}`)
	if err != nil {
		t.Fatalf("missing-device decision error = %v", err)
	}
	if missing["present"] != false || missing["action"] != "none" || missing["reason"] != "device_not_present" {
		t.Errorf("missing-device decision = %#v, want not present and none", missing)
	}
	if _, err := callTool(tools, "terminal_open_serial", app.WithLocalOperator(t.Context()), `{"port":"COM6"}`); err != nil {
		t.Errorf("terminal_open_serial under deny policy error = %v, want explicit manual open to remain allowed", err)
	}
}

// newPresentDeviceRegistry supplies a started Registry whose initial scan
// provides stable presence state without emitting discovery events or opening a
// serial endpoint.
func newPresentDeviceRegistry(t *testing.T, endpoints ...string) *device.Registry {
	t.Helper()
	registry, err := device.NewRegistry(device.ScannerFunc(func(context.Context) ([]device.Endpoint, error) {
		found := make([]device.Endpoint, 0, len(endpoints))
		for _, endpoint := range endpoints {
			found = append(found, device.Endpoint{Transport: "serial", Endpoint: endpoint})
		}
		return found, nil
	}))
	if err != nil {
		t.Fatalf("NewRegistry() error = %v", err)
	}
	if err := registry.Start(context.Background()); err != nil {
		t.Fatalf("Registry.Start() error = %v", err)
	}
	t.Cleanup(registry.Close)
	return registry
}

func TestTerminalToolsReadWriteAndCloseSession(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	terminal.recent = []byte("ready")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)

	read, err := callTool(tools, "terminal_read", context.Background(), `{"session_id":"session-1","max_bytes":32}`)
	if err != nil {
		t.Fatalf("terminal_read error = %v", err)
	}
	if got := read["data"]; got != "ready" {
		t.Errorf("read data = %v, want ready", got)
	}

	write, err := callTool(tools, "terminal_write", context.Background(), `{"session_id":"session-1","data":"status\n"}`)
	if err != nil {
		t.Fatalf("terminal_write error = %v", err)
	}
	if got := write["bytes_written"]; got != 7 {
		t.Errorf("bytes_written = %v, want 7", got)
	}
	if got := string(terminal.writtenData()); got != "status\n" {
		t.Errorf("write data = %q, want status newline", got)
	}
	if got := terminal.writeActors(); !reflect.DeepEqual(got, []session.Actor{session.ActorAgent}) {
		t.Errorf("write actors = %v, want [agent]", got)
	}

	closed, err := callTool(tools, "terminal_close", context.Background(), `{"session_id":"session-1"}`)
	if err != nil {
		t.Fatalf("terminal_close error = %v", err)
	}
	if got := closed["closed"]; got != true {
		t.Errorf("closed = %v, want true", got)
	}
	if terminal.State() != session.StateClosed {
		t.Errorf("session state = %s, want closed", terminal.State())
	}
	if _, ok := manager.Get("session-1"); ok {
		t.Error("terminal_close left the session registered")
	}
}

type shortFailedWriteSession struct{ *fakeSession }

func (s shortFailedWriteSession) Write(req session.WriteRequest) (int, error) {
	req.Data = req.Data[:1]
	n, err := s.fakeSession.Write(req)
	return n, errors.Join(err, io.ErrUnexpectedEOF)
}

func TestRawWritesReportConfirmedPrefixOnFailure(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	s := shortFailedWriteSession{newFakeSession("board")}
	if err := s.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(s); err != nil {
		t.Fatal(err)
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)
	for _, name := range []string{"terminal_write", "terminal_write_leased"} {
		input := `{"session_id":"board","data":"abc"}`
		if name == "terminal_write_leased" {
			if _, err := callTool(tools, "terminal_acquire_lease", t.Context(), `{"session_id":"board","owner":"fixture","type":"terminal"}`); err != nil {
				t.Fatal(err)
			}
			input = `{"session_id":"board","owner":"fixture","data":"abc"}`
		}
		result, err := callTool(tools, name, t.Context(), input)
		if !errors.Is(err, io.ErrUnexpectedEOF) || result["bytes_written"] != 1 || !strings.Contains(err.Error(), "confirmed byte count 1") {
			t.Fatal(name, result, err)
		}
	}
	if got := string(s.writtenData()); got != "aa" {
		t.Fatal("unexpected replay or incorrect prefix", got)
	}
}

func TestTakeoverWaitReportsConfirmedRawWritePrefix(t *testing.T) {
	notice := app.WaitNotice{Status: "user_takeover", Endpoint: "fixture"}
	prefix, _ := rawWriteResult(t.Context(), "board", 1, io.ErrUnexpectedEOF)
	for _, tc := range []struct {
		name   string
		result tool.Result
		count  bool
	}{
		{"terminal_write", prefix, true},
		{"terminal_write_leased", prefix, true},
		{"terminal_write", nil, false},
		{"terminal_exec", tool.Result{"bytes_written": 1, "output": "private"}, false},
	} {
		result, err := interruptedToolResult(tc.name, tc.result, notice)
		if !errors.Is(err, app.ErrAgentPaused) || result["wait"] != localizeWait(notice) {
			t.Fatalf("%s: lost takeover notice: %v, %v", tc.name, result, err)
		}
		want := tool.Result{"wait": localizeWait(notice)}
		if tc.count {
			want["bytes_written"] = 1
		}
		if !reflect.DeepEqual(result, want) || strings.Contains(err.Error(), "confirmed byte count 1") != tc.count {
			t.Errorf("%s: receipt %v, text %q", tc.name, result, err)
		}
	}
}

func TestTerminalWriteDecodesEncodingsBeforeWriting(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)

	tests := []struct {
		name  string
		input string
		want  []byte
	}{
		{name: "default utf8", input: `{"session_id":"session-1","data":"A\u0000B"}`, want: []byte{'A', 0, 'B'}},
		{name: "hex uppercase and whitespace", input: `{"session_id":"session-1","encoding":"hex","data":"55 AA\n01 af"}`, want: []byte{0x55, 0xAA, 0x01, 0xAF}},
		{name: "base64", input: `{"session_id":"session-1","encoding":"base64","data":"VaoBAgM="}`, want: []byte{0x55, 0xAA, 0x01, 0x02, 0x03}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := terminal.writtenData()
			result, err := callTool(tools, "terminal_write", context.Background(), tt.input)
			if err != nil {
				t.Fatalf("terminal_write error = %v", err)
			}
			if got := result["bytes_written"]; got != len(tt.want) {
				t.Errorf("bytes_written = %v, want %d", got, len(tt.want))
			}
			if got := terminal.writtenData(); !reflect.DeepEqual(got[len(before):], tt.want) {
				t.Errorf("newly written bytes = %x, want %x", got[len(before):], tt.want)
			}
		})
	}

	for _, input := range []string{
		`{"session_id":"session-1","encoding":"hex","data":"0"}`,
		`{"session_id":"session-1","encoding":"hex","data":"zz"}`,
		`{"session_id":"session-1","encoding":"base64","data":"not/base64"}`,
	} {
		before := terminal.writtenData()
		if _, err := callTool(tools, "terminal_write", context.Background(), input); err == nil {
			t.Errorf("terminal_write(%s) error = nil, want invalid encoding error", input)
		}
		if got := terminal.writtenData(); !reflect.DeepEqual(got, before) {
			t.Errorf("invalid input %s wrote %x, want no change", input, got)
		}
	}
}

func TestTerminalWriteRejectsInvalidActorWithoutWriting(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)

	_, err := callTool(tools, "terminal_write", context.Background(), `{"session_id":"session-1","data":"status","actor":"unknown"}`)
	if !errors.Is(err, session.ErrInvalidActor) {
		t.Errorf("terminal_write error = %v, want ErrInvalidActor", err)
	}
	if got := terminal.writtenData(); len(got) != 0 {
		t.Errorf("invalid actor wrote %q, want no Session data", got)
	}
}

func TestTerminalWriteToolsRejectOversizedDecodedPayload(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	tools, err := NewTools(application)
	if err != nil {
		t.Fatalf("NewTools() error = %v", err)
	}
	payload := base64.StdEncoding.EncodeToString(make([]byte, app.MaxSessionWriteBytes+1))

	ordinaryInput := fmt.Sprintf(`{"session_id":"session-1","encoding":"base64","data":%q}`, payload)
	if _, err := callTool(tools, "terminal_write", context.Background(), ordinaryInput); !errors.Is(err, app.ErrWritePayloadTooLarge) {
		t.Errorf("terminal_write error = %v, want ErrWritePayloadTooLarge", err)
	}
	if got := len(terminal.writtenData()); got != 0 {
		t.Fatalf("terminal_write wrote %d bytes, want 0", got)
	}

	if _, err := application.AcquireLease(app.WithLocalOperator(t.Context()), "session-1", "owner", app.LeaseTypeTerminal); err != nil {
		t.Fatalf("AcquireLease() error = %v", err)
	}
	leasedInput := fmt.Sprintf(`{"session_id":"session-1","owner":"owner","encoding":"base64","data":%q}`, payload)
	if _, err := callTool(tools, "terminal_write_leased", context.Background(), leasedInput); !errors.Is(err, app.ErrWritePayloadTooLarge) {
		t.Errorf("terminal_write_leased error = %v, want ErrWritePayloadTooLarge", err)
	}
	if got := len(terminal.writtenData()); got != 0 {
		t.Errorf("terminal_write_leased wrote %d bytes, want 0", got)
	}
}

func TestTerminalWriteLeasedRejectsMissingLease(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatal(err)
	}
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewTools(application)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := callTool(tools, "terminal_write_leased", context.Background(), `{"session_id":"session-1","owner":"stale-owner","data":"blocked"}`); !errors.Is(err, app.ErrLeaseNotOwned) {
		t.Fatalf("terminal_write_leased error = %v, want ErrLeaseNotOwned", err)
	}
	if got := len(terminal.writtenData()); got != 0 {
		t.Fatalf("terminal_write_leased wrote %d bytes without an active lease", got)
	}
}

func TestTerminalExecSchemaAndInputValidation(t *testing.T) {
	manager := session.NewManager()
	tools := newTestApplicationTools(t, app.Dependencies{Manager: manager})
	execute := findTool(t, tools, "terminal_exec")
	schema := execute.InputSchema()
	if !slices.Equal(schema.Required, []string{"command"}) || len(schema.OneOf) != 3 {
		t.Errorf("terminal_exec requires a command and exactly one target: %+v", schema)
	}
	for i, key := range []string{"channel", "channel_id", "session_id"} {
		if len(schema.OneOf) <= i || !slices.Equal(schema.OneOf[i].Required, []string{key}) {
			t.Fatalf("missing target alternative %s", key)
		}
	}
	if _, ok := schema.Properties["actor"]; ok {
		t.Error("terminal_exec schema unexpectedly exposes actor")
	}
	if _, err := execute.Call(app.WithLocalOperator(t.Context()), json.RawMessage(`{"session_id":"SER-1","command":"pwd\nwhoami"}`)); !errors.Is(err, app.ErrTerminalCommandControlCharacter) {
		t.Fatalf("terminal_exec multiline error = %v, want ErrTerminalCommandControlCharacter", err)
	}
	if _, err := execute.Call(app.WithLocalOperator(t.Context()), json.RawMessage(`{"session_id":"SER-1","command":"pwd","timeout_ms":0}`)); !errors.Is(err, ErrInvalidWaitTimeout) {
		t.Fatalf("terminal_exec timeout error = %v, want ErrInvalidWaitTimeout", err)
	}
	if _, err := execute.Call(app.WithLocalOperator(t.Context()), json.RawMessage(`{"session_id":"missing","command":"pwd"}`)); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("terminal_exec missing Session error = %v, want ErrSessionNotFound", err)
	}
}

func TestDecodePayloadEnforcesLimitForEveryEncoding(t *testing.T) {
	oversized := bytes.Repeat([]byte("x"), app.MaxSessionWriteBytes+1)
	tests := []struct {
		name     string
		encoding string
		data     string
	}{
		{name: "utf8", encoding: "utf8", data: string(oversized)},
		{name: "hex", encoding: "hex", data: hex.EncodeToString(oversized)},
		{name: "base64", encoding: "base64", data: base64.StdEncoding.EncodeToString(oversized)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := decodePayload(test.encoding, test.data); !errors.Is(err, app.ErrWritePayloadTooLarge) {
				t.Fatalf("decodePayload() error = %v, want ErrWritePayloadTooLarge", err)
			}
		})
	}

	exact := bytes.Repeat([]byte("y"), app.MaxSessionWriteBytes)
	decoded, err := decodePayload("base64", base64.StdEncoding.EncodeToString(exact))
	if err != nil {
		t.Fatalf("decodePayload(exact limit) error = %v", err)
	}
	if len(decoded) != app.MaxSessionWriteBytes {
		t.Fatalf("decoded bytes = %d, want %d", len(decoded), app.MaxSessionWriteBytes)
	}
}

func TestTerminalReadActivityReturnsActorAndLosslessPayload(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)
	if _, err := callTool(tools, "terminal_write", context.Background(), `{"session_id":"session-1","data":"human\u0000input","actor":"user"}`); err != nil {
		t.Fatalf("terminal_write error = %v", err)
	}

	result, err := callTool(tools, "terminal_read_activity", context.Background(), `{"session_id":"session-1"}`)
	if err != nil {
		t.Fatalf("terminal_read_activity error = %v", err)
	}
	events, ok := result["events"].([]activityEventResult)
	if !ok || len(events) != 1 {
		t.Fatalf("events = %#v, want one activityEventResult", result["events"])
	}
	event := events[0]
	if event.Actor != "user" || event.Operation != "write" || event.Encoding != "base64" || event.Data != "aHVtYW4AaW5wdXQ=" || event.Timestamp == "" {
		t.Errorf("event = %+v, want user write Base64 payload and timestamp", event)
	}
	if result["next"] != uint64(1) || result["dropped"] != false {
		t.Errorf("activity cursor result = %#v, want next=1 dropped=false", result)
	}
}

func TestTerminalReadEncodesRawBytesWithoutChangingCursor(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	terminal.recent = []byte{0x00, 0xFF, 0x55}
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)

	for _, tt := range []struct {
		encoding string
		want     string
	}{
		{encoding: "hex", want: "00ff55"},
		{encoding: "base64", want: "AP9V"},
	} {
		result, err := callTool(tools, "terminal_read", context.Background(), fmt.Sprintf(`{"session_id":"session-1","encoding":%q}`, tt.encoding))
		if err != nil {
			t.Fatalf("terminal_read(%s) error = %v", tt.encoding, err)
		}
		if result["data"] != tt.want || result["bytes_read"] != 3 || result["next"] != uint64(3) {
			t.Errorf("terminal_read(%s) = %#v, want encoded three-byte chunk with next=3", tt.encoding, result)
		}
	}
	if _, err := callTool(tools, "terminal_read", context.Background(), `{"session_id":"session-1"}`); !errors.Is(err, ErrInvalidUTF8Output) {
		t.Errorf("terminal_read utf8 binary error = %v, want ErrInvalidUTF8Output", err)
	}
}

func TestTerminalWaitTimeoutAndParentCancellation(t *testing.T) {
	manager := session.NewManager()
	terminal := newWaitingSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)

	if _, err := callTool(tools, "terminal_read", context.Background(), `{"session_id":"session-1","cursor":0,"timeout_ms":1}`); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("timeout error = %v, want context.DeadlineExceeded", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := callTool(tools, "terminal_read", ctx, `{"session_id":"session-1","cursor":0,"timeout_ms":1000}`); !errors.Is(err, context.Canceled) {
		t.Errorf("parent cancellation error = %v, want context.Canceled", err)
	}
	for _, input := range []string{
		`{"session_id":"session-1","cursor":0,"timeout_ms":0}`,
		`{"session_id":"session-1","cursor":0,"timeout_ms":86400001}`,
		`{"session_id":"session-1","timeout_ms":1}`,
	} {
		if _, err := callTool(tools, "terminal_read", context.Background(), input); err == nil {
			t.Errorf("terminal_read(%s) error = nil, want timeout validation error", input)
		}
	}

	resultCh := make(chan tool.Result, 1)
	errCh := make(chan error, 1)
	go func() {
		result, err := callTool(tools, "terminal_read", context.Background(), `{"session_id":"session-1","cursor":0,"timeout_ms":1000,"encoding":"hex"}`)
		resultCh <- result
		errCh <- err
	}()
	terminal.emit(session.OutputChunk{Data: []byte{0, 0xFF}, Next: 2})
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("data-before-timeout error = %v", err)
		}
		if result := <-resultCh; result["data"] != "00ff" || result["bytes_read"] != 2 {
			t.Errorf("data-before-timeout result = %#v", result)
		}
	case <-time.After(time.Second):
		t.Fatal("terminal wait did not return after data")
	}
	if err := terminal.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if _, err := callTool(tools, "terminal_read", context.Background(), `{"session_id":"session-1","cursor":2,"timeout_ms":1}`); !errors.Is(err, io.EOF) {
		t.Errorf("closed session wait error = %v, want io.EOF", err)
	}
}

func TestTerminalToolsRejectInvalidSessionIDAndHonorCancellation(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)

	if _, err := callTool(tools, "terminal_write", context.Background(), `{"session_id":"missing","data":"status"}`); !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("write missing session error = %v, want ErrSessionNotFound", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := callTool(tools, "terminal_read", ctx, `{"session_id":"session-1","cursor":0}`); !errors.Is(err, context.Canceled) {
		t.Errorf("read cancelled context error = %v, want context.Canceled", err)
	}
	if _, err := callTool(tools, "terminal_open_serial", ctx, `{}`); !errors.Is(err, context.Canceled) {
		t.Errorf("open_serial cancelled context error = %v, want context.Canceled", err)
	}
}

func TestTerminalToolsPreserveUnderlyingErrors(t *testing.T) {
	manager := session.NewManager()
	deviceErr := errors.New("device write failed")
	terminal := newFakeSession("session-1")
	terminal.writeErr = deviceErr
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)

	if _, err := callTool(tools, "terminal_write", context.Background(), `{"session_id":"session-1","data":"status"}`); !errors.Is(err, deviceErr) {
		t.Errorf("write error = %v, want to unwrap device error", err)
	}
}

func TestTerminalListSessionsReturnsSortedSnapshot(t *testing.T) {
	manager := session.NewManager()
	for _, entry := range []struct {
		id       string
		endpoint string
		label    string
	}{
		{id: "session-b", endpoint: "COM6", label: "zynq-debug"},
		{id: "session-a", endpoint: "COM8", label: "imx6ull-left"},
	} {
		if err := manager.RegisterWithMetadata(newFakeSession(entry.id), session.SessionMetadata{Transport: "serial", Endpoint: entry.endpoint, Label: entry.label}); err != nil {
			t.Fatalf("RegisterWithMetadata(%q) error = %v", entry.id, err)
		}
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)
	result, err := callTool(tools, "terminal_list_sessions", context.Background(), `{}`)
	if err != nil {
		t.Fatalf("terminal_list_sessions error = %v", err)
	}
	sessions, ok := result["sessions"].([]sessionSummary)
	if !ok {
		t.Fatalf("sessions = %#v, want []sessionSummary", result["sessions"])
	}
	for _, summary := range sessions {
		if summary.Control == nil || summary.Control.SessionID != summary.ID || summary.Control.State != "idle" || summary.Control.Version == "" {
			t.Fatalf("open Session lacks its own idle control generation: %+v", summary)
		}
	}
	if len(sessions) != 2 {
		t.Fatalf("expected two open Sessions, got %d", len(sessions))
	}
	firstControl, secondControl := *sessions[0].Control, *sessions[1].Control
	if firstControl.Version == secondControl.Version {
		t.Fatal("independent Sessions share a control generation")
	}
	first, _ := manager.RegistrationIdentity("session-b", "SER-1")
	second, _ := manager.RegistrationIdentity("session-a", "SER-2")
	if want := []sessionSummary{
		{Binding: &app.SessionChannelBinding{}, ID: "session-b", Generation: first, Reference: "SER-1", Transport: "serial", Endpoint: "COM6", Label: "zynq-debug", State: "open", Control: &firstControl},
		{Binding: &app.SessionChannelBinding{}, ID: "session-a", Generation: second, Reference: "SER-2", Transport: "serial", Endpoint: "COM8", Label: "imx6ull-left", State: "open", Control: &secondControl},
	}; !reflect.DeepEqual(sessions, want) {
		t.Errorf("sessions = %#v, want %#v", sessions, want)
	}
	if _, err := callTool(tools, "terminal_close", context.Background(), `{"session_id":"session-a"}`); err != nil {
		t.Fatalf("terminal_close error = %v", err)
	}
	result, err = callTool(tools, "terminal_list_sessions", context.Background(), `{}`)
	if err != nil {
		t.Fatalf("terminal_list_sessions after close error = %v", err)
	}
	sessions = result["sessions"].([]sessionSummary)
	if want := []sessionSummary{{Binding: &app.SessionChannelBinding{}, ID: "session-b", Generation: first, Reference: "SER-1", Transport: "serial", Endpoint: "COM6", Label: "zynq-debug", State: "open", Control: &firstControl}}; !reflect.DeepEqual(sessions, want) {
		t.Errorf("sessions after close = %#v, want %#v", sessions, want)
	}
}

func TestTerminalListSessionsAllowsEmptyAndDuplicateLabels(t *testing.T) {
	manager := session.NewManager()
	for _, entry := range []struct {
		id       string
		endpoint string
		label    string
	}{
		{id: "session-a", endpoint: "COM8", label: "board"},
		{id: "session-b", endpoint: "COM6", label: "board"},
		{id: "session-c", endpoint: "COM3"},
	} {
		terminal := newFakeSession(entry.id)
		if err := terminal.Connect(context.Background()); err != nil {
			t.Fatalf("Connect(%q) error = %v", entry.id, err)
		}
		if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: entry.endpoint, Label: entry.label}); err != nil {
			t.Fatalf("RegisterWithMetadata(%q) error = %v", entry.id, err)
		}
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)
	result, err := callTool(tools, "terminal_list_sessions", context.Background(), `{}`)
	if err != nil {
		t.Fatalf("terminal_list_sessions error = %v", err)
	}
	sessions := result["sessions"].([]sessionSummary)
	if got := []string{sessions[0].Label, sessions[1].Label, sessions[2].Label}; !reflect.DeepEqual(got, []string{"board", "board", ""}) {
		t.Errorf("labels = %q, want duplicate labels and a stable empty label", got)
	}
	if _, err := callTool(tools, "terminal_write", context.Background(), `{"session_id":"session-b","data":"status"}`); err != nil {
		t.Errorf("terminal_write by session ID with duplicate labels error = %v", err)
	}
	if _, err := callTool(tools, "terminal_write", context.Background(), `{"session_id":"board","data":"status"}`); !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("terminal_write by label error = %v, want ErrSessionNotFound", err)
	}
}

func TestLeaseToolsBlockOrdinaryWritesAndExposeSessionState(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM8"}); err != nil {
		t.Fatal(err)
	}
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewTools(application)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := callTool(tools, "terminal_acquire_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner","type":"file-transfer"}`)
	if err != nil {
		t.Fatalf("terminal_acquire_lease error = %v", err)
	}
	transferID := lease["transfer_id"].(string)
	originalExpiry := lease["expires_at"].(string)
	time.Sleep(time.Millisecond)
	renewed, err := callTool(tools, "terminal_renew_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner"}`)
	if err != nil {
		t.Fatalf("terminal_renew_lease error = %v", err)
	}
	if renewed["expires_at"].(string) <= originalExpiry {
		t.Errorf("renewed expiry = %q, want after %q", renewed["expires_at"], originalExpiry)
	}
	if _, err := callTool(tools, "terminal_write", context.Background(), `{"session_id":"SER-1","data":"blocked"}`); !errors.Is(err, app.ErrSessionBusy) || !strings.Contains(err.Error(), "Session SER-1 is locked by file-transfer") {
		t.Errorf("terminal_write while leased error = %v, want friendly busy error", err)
	}
	if _, err := callTool(tools, "terminal_write_leased", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner","data":"allowed"}`); err != nil {
		t.Fatalf("terminal_write_leased error = %v", err)
	}
	result, err := callTool(tools, "terminal_list_sessions", context.Background(), `{}`)
	if err != nil {
		t.Fatal(err)
	}
	sessions := result["sessions"].([]sessionSummary)
	if len(sessions) != 1 || sessions[0].Lease == nil || sessions[0].Lease.Type != "file-transfer" || sessions[0].Lease.TransferID != transferID || sessions[0].Lease.State != "active" {
		t.Errorf("terminal_list_sessions lease = %#v, want active file-transfer", sessions)
	}
	if _, err := callTool(tools, "terminal_release_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner"}`); err != nil {
		t.Fatalf("terminal_release_lease error = %v", err)
	}
	if _, err := callTool(tools, "terminal_write", context.Background(), `{"session_id":"SER-1","data":"restored"}`); err != nil {
		t.Fatalf("terminal_write after release error = %v", err)
	}
	if got := string(terminal.writtenData()); got != "allowedrestored" {
		t.Errorf("written data = %q, want allowedrestored", got)
	}
}

func TestFileTransferCancelToolsPauseAtCheckpointAndReportCancellation(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM8"}); err != nil {
		t.Fatal(err)
	}
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewTools(application)
	if err != nil {
		t.Fatal(err)
	}
	inactive, err := callTool(tools, "terminal_begin_file_transfer_cancel", context.Background(), `{"session_id":"SER-1"}`)
	if err != nil || inactive["active"] != false {
		t.Fatalf("inactive begin = %#v, %v", inactive, err)
	}
	lease, err := callTool(tools, "terminal_acquire_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner","type":"file-transfer"}`)
	if err != nil {
		t.Fatal(err)
	}
	transferID := lease["transfer_id"].(string)
	if _, err := callTool(tools, "terminal_report_file_transfer", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","owner":"transfer-owner","transfer_id":%q,"type":"FILE_TRANSFER_PROGRESS","metadata":{"sent":24576,"total":65536,"percent":37.5}}`, transferID)); err != nil {
		t.Fatal(err)
	}
	begin, err := callTool(tools, "terminal_begin_file_transfer_cancel", context.Background(), `{"session_id":"SER-1"}`)
	if err != nil || begin["active"] != true || begin["request_id"] == "" {
		t.Fatalf("active begin = %#v, %v", begin, err)
	}
	requestID := begin["request_id"].(string)
	checkpoint := make(chan tool.Result, 1)
	go func() {
		result, _ := callTool(tools, "terminal_file_transfer_checkpoint", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner"}`)
		checkpoint <- result
	}()
	select {
	case <-checkpoint:
		t.Fatal("checkpoint returned before the confirmation answer")
	case <-time.After(20 * time.Millisecond):
	}
	resolved, err := callTool(tools, "terminal_resolve_file_transfer_cancel", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","request_id":%q,"cancel":false}`, requestID))
	if err != nil || resolved["state"] != "resumed" {
		t.Fatalf("decline result = %#v, %v", resolved, err)
	}
	if result := <-checkpoint; result["action"] != "continue" {
		t.Fatalf("checkpoint = %#v, want continue", result)
	}

	begin, err = callTool(tools, "terminal_begin_file_transfer_cancel", context.Background(), `{"session_id":"SER-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	requestID = begin["request_id"].(string)
	resolution := make(chan tool.Result, 1)
	go func() {
		result, _ := callTool(tools, "terminal_resolve_file_transfer_cancel", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","request_id":%q,"cancel":true}`, requestID))
		resolution <- result
	}()
	checkpointResult, err := callTool(tools, "terminal_file_transfer_checkpoint", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner"}`)
	if err != nil || checkpointResult["action"] != "cancel" {
		t.Fatalf("confirmed checkpoint = %#v, %v", checkpointResult, err)
	}
	if _, err := callTool(tools, "terminal_report_file_transfer", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","owner":"transfer-owner","transfer_id":%q,"type":"FILE_TRANSFER_FAILED","metadata":{"error":"user_cancelled","sent":24576,"total":65536,"percent":37.5}}`, transferID)); err != nil {
		t.Fatal(err)
	}
	if _, err := callTool(tools, "terminal_release_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner"}`); err != nil {
		t.Fatal(err)
	}
	if result := <-resolution; result["state"] != "cancelled" || result["transferred"] != int64(24576) {
		t.Fatalf("confirmed resolution = %#v", result)
	}
	events, err := callTool(tools, "terminal_session_events", context.Background(), `{"session_id":"SER-1","max_events":16}`)
	if err != nil {
		t.Fatal(err)
	}
	encoded := events["events"].([]sessionEventResult)
	if got := encoded[len(encoded)-1]; got.Type != string(session.EventFileTransferCancelled) || got.Metadata["transfer_id"] != transferID || got.Metadata["reason"] != "user_cancelled" {
		t.Fatalf("last event = %#v, want FILE_TRANSFER_CANCELLED", got)
	}
}

func TestWaitFileTransferReturnsCancelledAfterLeaseRelease(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM8"}); err != nil {
		t.Fatal(err)
	}
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewTools(application)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := callTool(tools, "terminal_acquire_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner","type":"file-transfer"}`)
	if err != nil {
		t.Fatal(err)
	}
	transferID := lease["transfer_id"].(string)
	if _, err := callTool(tools, "terminal_report_file_transfer", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","owner":"transfer-owner","transfer_id":%q,"type":"FILE_TRANSFER_STARTED","metadata":{"total":98304}}`, transferID)); err != nil {
		t.Fatal(err)
	}
	events, err := callTool(tools, "terminal_session_events", context.Background(), `{"session_id":"SER-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	cursor := events["next"].(uint64)

	type waitResult struct {
		result tool.Result
		err    error
	}
	waited := make(chan waitResult, 1)
	go func() {
		result, waitErr := callTool(tools, "terminal_wait_file_transfer", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","transfer_id":%q,"cursor":%d}`, transferID, cursor))
		waited <- waitResult{result: result, err: waitErr}
	}()
	if _, err := callTool(tools, "terminal_report_file_transfer", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","owner":"transfer-owner","transfer_id":%q,"type":"FILE_TRANSFER_PROGRESS","metadata":{"sent":32768,"total":98304,"percent":33.3}}`, transferID)); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-waited:
		t.Fatalf("wait returned for progress event: %#v, %v", result.result, result.err)
	case <-time.After(20 * time.Millisecond):
	}

	begin, err := callTool(tools, "terminal_begin_file_transfer_cancel", context.Background(), `{"session_id":"SER-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	requestID := begin["request_id"].(string)
	resolved := make(chan error, 1)
	go func() {
		_, resolveErr := callTool(tools, "terminal_resolve_file_transfer_cancel", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","request_id":%q,"cancel":true}`, requestID))
		resolved <- resolveErr
	}()
	checkpoint, err := callTool(tools, "terminal_file_transfer_checkpoint", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner"}`)
	if err != nil || checkpoint["action"] != "cancel" {
		t.Fatalf("checkpoint = %#v, %v, want cancel", checkpoint, err)
	}
	if _, err := callTool(tools, "terminal_release_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner"}`); err != nil {
		t.Fatal(err)
	}
	if err := <-resolved; err != nil {
		t.Fatal(err)
	}

	select {
	case result := <-waited:
		if result.err != nil {
			t.Fatal(result.err)
		}
		if result.result["state"] != "cancelled" || result.result["transfer_id"] != transferID || result.result["lease_released"] != true {
			t.Fatalf("wait result = %#v, want cancelled", result.result)
		}
		event, ok := result.result["event"].(sessionEventResult)
		if !ok || event.Type != string(session.EventFileTransferCancelled) || event.Metadata["reason"] != "user_cancelled" || event.Metadata["lease_released"] != true {
			t.Fatalf("terminal event = %#v, want released user cancellation", result.result["event"])
		}
	case <-time.After(time.Second):
		t.Fatal("file-transfer wait did not return after confirmed cancellation")
	}
}

func TestWaitFileTransferWaitsForMatchingLeaseRelease(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM8"}); err != nil {
		t.Fatal(err)
	}
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewTools(application)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := callTool(tools, "terminal_acquire_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner","type":"file-transfer"}`)
	if err != nil {
		t.Fatal(err)
	}
	transferID := lease["transfer_id"].(string)
	events, err := callTool(tools, "terminal_session_events", context.Background(), `{"session_id":"SER-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	cursor := events["next"].(uint64)

	type waitResult struct {
		result tool.Result
		err    error
	}
	waited := make(chan waitResult, 1)
	go func() {
		result, waitErr := callTool(tools, "terminal_wait_file_transfer", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","transfer_id":%q,"cursor":%d}`, transferID, cursor))
		waited <- waitResult{result: result, err: waitErr}
	}()
	completed := fmt.Sprintf(`{"session_id":"SER-1","owner":"transfer-owner","transfer_id":%q,"type":"FILE_TRANSFER_COMPLETED","metadata":{"source_path":"app.bin","requested_path":"/tmp/cterm/mcp-files/app.bin","resolved_path":"/tmp/cterm/mcp-files/app_1.bin","renamed":true,"sha256":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}}`, transferID)
	if _, err := callTool(tools, "terminal_report_file_transfer", context.Background(), completed); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-waited:
		t.Fatalf("wait returned before lease release: %#v, %v", result.result, result.err)
	case <-time.After(20 * time.Millisecond):
	}
	if _, err := callTool(tools, "terminal_write", context.Background(), `{"session_id":"SER-1","data":"blocked"}`); !errors.Is(err, app.ErrSessionBusy) {
		t.Fatalf("write before release error = %v, want ErrSessionBusy", err)
	}
	terminal.PublishEvent(session.Event{Type: session.EventLeaseReleased, Metadata: map[string]any{"type": string(app.LeaseTypeFileTransfer), "transfer_id": "FT-unrelated"}})
	select {
	case result := <-waited:
		t.Fatalf("wait returned for unrelated release: %#v, %v", result.result, result.err)
	case <-time.After(20 * time.Millisecond):
	}
	if _, err := callTool(tools, "terminal_release_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner"}`); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-waited:
		if result.err != nil || result.result["state"] != "completed" || result.result["resolved_path"] != "/tmp/cterm/mcp-files/app_1.bin" || result.result["transfer_id"] != transferID || result.result["lease_released"] != true {
			t.Fatalf("released wait result = %#v, %v", result.result, result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("file-transfer wait did not return after matching lease release")
	}
	if _, err := callTool(tools, "terminal_write", context.Background(), `{"session_id":"SER-1","data":"ready"}`); err != nil {
		t.Fatalf("write after wait returned = %v", err)
	}
}

func TestWaitFileTransferPreservesDirectoryVerificationMetadata(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM8"}); err != nil {
		t.Fatal(err)
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)
	lease, err := callTool(tools, "terminal_acquire_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner","type":"file-transfer"}`)
	if err != nil {
		t.Fatal(err)
	}
	transferID := lease["transfer_id"].(string)
	events, err := callTool(tools, "terminal_session_events", context.Background(), `{"session_id":"SER-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	cursor := events["next"].(uint64)
	completed := fmt.Sprintf(`{"session_id":"SER-1","owner":"transfer-owner","transfer_id":%q,"type":"FILE_TRANSFER_COMPLETED","metadata":{"kind":"directory","directory_mode":"files","checksum_scope":"manifest","files_verified":3,"source_path":"build","requested_path":"/tmp/build","resolved_path":"/tmp/build_1","renamed":true,"sha256":%q}}`, transferID, strings.Repeat("a", 64))
	if _, err := callTool(tools, "terminal_report_file_transfer", context.Background(), completed); err != nil {
		t.Fatal(err)
	}
	if _, err := callTool(tools, "terminal_release_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner"}`); err != nil {
		t.Fatal(err)
	}
	result, err := callTool(tools, "terminal_wait_file_transfer", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","transfer_id":%q,"cursor":%d,"timeout_ms":1000}`, transferID, cursor))
	if err != nil {
		t.Fatal(err)
	}
	// Check the JSON result consumed by MCP clients, including additive metadata
	// inside event. The existing wait tool must not discard manifest semantics.
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		State         string `json:"state"`
		LeaseReleased bool   `json:"lease_released"`
		Event         struct {
			Metadata struct {
				Kind          string `json:"kind"`
				DirectoryMode string `json:"directory_mode"`
				ChecksumScope string `json:"checksum_scope"`
				FilesVerified int    `json:"files_verified"`
				ResolvedPath  string `json:"resolved_path"`
				SHA256        string `json:"sha256"`
			} `json:"metadata"`
		} `json:"event"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	m := decoded.Event.Metadata
	if decoded.State != "completed" || !decoded.LeaseReleased || m.Kind != "directory" || m.DirectoryMode != "files" || m.ChecksumScope != "manifest" || m.FilesVerified != 3 || m.ResolvedPath != "/tmp/build_1" || m.SHA256 != strings.Repeat("a", 64) {
		t.Fatalf("directory result lost verification metadata: %s", encoded)
	}
}

func TestReportFileTransferRequiresMatchingLeaseAndCompleteMetadata(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM8"}); err != nil {
		t.Fatal(err)
	}
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewTools(application)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := callTool(tools, "terminal_acquire_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner","type":"file-transfer"}`)
	if err != nil {
		t.Fatal(err)
	}
	transferID := lease["transfer_id"].(string)
	metadata := `"source_path":"app.bin","requested_path":"/tmp/app.bin","resolved_path":"/tmp/app_1.bin","renamed":true`
	wrongOwner := fmt.Sprintf(`{"session_id":"SER-1","owner":"other-owner","transfer_id":%q,"type":"FILE_TRANSFER_COMPLETED","metadata":{%s}}`, transferID, metadata)
	if _, err := callTool(tools, "terminal_report_file_transfer", context.Background(), wrongOwner); !errors.Is(err, app.ErrLeaseNotOwned) {
		t.Fatalf("wrong owner error = %v, want ErrLeaseNotOwned", err)
	}
	wrongTransfer := fmt.Sprintf(`{"session_id":"SER-1","owner":"transfer-owner","transfer_id":"FT-wrong","type":"FILE_TRANSFER_COMPLETED","metadata":{%s}}`, metadata)
	if _, err := callTool(tools, "terminal_report_file_transfer", context.Background(), wrongTransfer); !errors.Is(err, app.ErrFileTransferIDMismatch) {
		t.Fatalf("wrong transfer ID error = %v, want ErrFileTransferIDMismatch", err)
	}
	for _, tt := range []struct {
		name     string
		metadata string
		field    string
	}{
		{name: "source type", metadata: `{"source_path":7,"requested_path":"/tmp/app.bin","resolved_path":"/tmp/app_1.bin","renamed":true}`, field: "source_path"},
		{name: "requested missing", metadata: `{"source_path":"app.bin","resolved_path":"/tmp/app_1.bin","renamed":true}`, field: "requested_path"},
		{name: "resolved missing", metadata: `{"source_path":"app.bin","requested_path":"/tmp/app.bin","renamed":true}`, field: "resolved_path"},
		{name: "renamed type", metadata: `{"source_path":"app.bin","requested_path":"/tmp/app.bin","resolved_path":"/tmp/app_1.bin","renamed":"true"}`, field: "renamed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input := fmt.Sprintf(`{"session_id":"SER-1","owner":"transfer-owner","transfer_id":%q,"type":"FILE_TRANSFER_COMPLETED","metadata":%s}`, transferID, tt.metadata)
			if _, err := callTool(tools, "terminal_report_file_transfer", context.Background(), input); err == nil || !strings.Contains(err.Error(), tt.field) {
				t.Fatalf("invalid completion error = %v, want %s validation", err, tt.field)
			}
		})
	}
}

func TestWaitFileTransferRejectsIncompleteCompletedEvent(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM8"}); err != nil {
		t.Fatal(err)
	}
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewTools(application)
	if err != nil {
		t.Fatal(err)
	}
	events, err := callTool(tools, "terminal_session_events", context.Background(), `{"session_id":"SER-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	cursor := events["next"].(uint64)
	terminal.PublishEvent(session.Event{Type: session.EventFileTransferCompleted, Metadata: map[string]any{"transfer_id": "FT-invalid", "source_path": "app.bin", "renamed": true}})
	terminal.PublishEvent(session.Event{Type: session.EventLeaseReleased, Metadata: map[string]any{"type": string(app.LeaseTypeFileTransfer), "transfer_id": "FT-invalid"}})
	_, err = callTool(tools, "terminal_wait_file_transfer", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","transfer_id":"FT-invalid","cursor":%d}`, cursor))
	if !errors.Is(err, ErrInvalidCompletedFileTransferEvent) {
		t.Fatalf("incomplete wait error = %v, want ErrInvalidCompletedFileTransferEvent", err)
	}
}

func TestWaitFileTransferReturnsOtherTerminalStatesAndValidatesInput(t *testing.T) {
	for _, tt := range []struct {
		name     string
		typ      session.EventType
		state    string
		metadata map[string]any
	}{
		{name: "completed send", typ: session.EventFileTransferCompleted, state: "completed", metadata: map[string]any{
			"source_path":    "app.bin",
			"requested_path": "/tmp/cterm/mcp-files/app.bin",
			"resolved_path":  "/tmp/cterm/mcp-files/app_1.bin",
			"renamed":        true,
			"sha256":         "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		}},
		{name: "completed receive", typ: session.EventFileTransferCompleted, state: "completed", metadata: map[string]any{
			"source_path":    "/var/log/app.log",
			"requested_path": "./app.log",
			"resolved_path":  "./app_1.log",
			"renamed":        true,
			"sha256":         "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
		}},
		{name: "failed", typ: session.EventFileTransferFailed, state: "failed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			manager := session.NewManager()
			terminal := newFakeSession("session-1")
			if err := terminal.Connect(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM8"}); err != nil {
				t.Fatal(err)
			}
			application, err := app.New(app.Dependencies{Manager: manager})
			if err != nil {
				t.Fatal(err)
			}
			tools, err := NewTools(application)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := callTool(tools, "terminal_wait_file_transfer", context.Background(), `{"session_id":"SER-1"}`); !errors.Is(err, ErrFileTransferWaitCursorRequired) {
				t.Fatalf("missing cursor error = %v, want ErrFileTransferWaitCursorRequired", err)
			}
			if _, err := callTool(tools, "terminal_wait_file_transfer", context.Background(), `{"session_id":"SER-1","cursor":0}`); !errors.Is(err, ErrFileTransferWaitIDRequired) {
				t.Fatalf("missing transfer_id error = %v, want ErrFileTransferWaitIDRequired", err)
			}
			events, err := callTool(tools, "terminal_session_events", context.Background(), `{"session_id":"SER-1"}`)
			if err != nil {
				t.Fatal(err)
			}
			cursor := events["next"].(uint64)
			metadata := tt.metadata
			if metadata == nil {
				metadata = map[string]any{"total": 1}
			}
			transferID := "FT-test-" + tt.state
			metadata["transfer_id"] = transferID
			terminal.PublishEvent(session.Event{Type: tt.typ, Metadata: metadata})
			terminal.PublishEvent(session.Event{Type: session.EventLeaseReleased, Metadata: map[string]any{"type": string(app.LeaseTypeFileTransfer), "transfer_id": transferID}})
			result, err := callTool(tools, "terminal_wait_file_transfer", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","transfer_id":%q,"cursor":%d}`, transferID, cursor))
			if err != nil || result["state"] != tt.state {
				t.Fatalf("terminal_wait_file_transfer = %#v, %v, want %q", result, err, tt.state)
			}
			if result["transfer_id"] != transferID || result["lease_released"] != true {
				t.Errorf("terminal result identity/release = %#v", result)
			}
			if tt.state == "completed" {
				if result["source_path"] != metadata["source_path"] || result["requested_path"] != metadata["requested_path"] || result["resolved_path"] != metadata["resolved_path"] || result["renamed"] != true || result["sha256"] != metadata["sha256"] {
					t.Errorf("completed transfer result = %#v, want promoted resolved path metadata", result)
				}
			} else if _, ok := result["resolved_path"]; ok {
				t.Errorf("failed transfer result unexpectedly contains resolved_path: %#v", result)
			}
		})
	}
}

func TestWaitFileTransferHonorsTimeout(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM8"}); err != nil {
		t.Fatal(err)
	}
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewTools(application)
	if err != nil {
		t.Fatal(err)
	}
	events, err := callTool(tools, "terminal_session_events", context.Background(), `{"session_id":"SER-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	cursor := events["next"].(uint64)
	_, err = callTool(tools, "terminal_wait_file_transfer", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","transfer_id":"FT-timeout","cursor":%d,"timeout_ms":1}`, cursor))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("terminal_wait_file_transfer timeout error = %v, want context.DeadlineExceeded", err)
	}
}

func TestSessionEventsToolReturnsLifecycleLeaseAndFileProgressWithoutTerminalData(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM8"}); err != nil {
		t.Fatal(err)
	}
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewTools(application)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := callTool(tools, "terminal_session_attach", context.Background(), `{"session_id":"SER-1","actor":"system"}`); err == nil {
		t.Fatal("accepted caller-supplied attachment provenance")
	}
	if _, err := callTool(tools, "terminal_session_attach", context.Background(), `{"session_id":"SER-1"}`); err != nil {
		t.Fatal(err)
	}
	lease, err := callTool(tools, "terminal_acquire_lease", context.Background(), `{"session_id":"SER-1","owner":"transfer-owner","type":"file-transfer"}`)
	if err != nil {
		t.Fatal(err)
	}
	transferID := lease["transfer_id"].(string)
	if _, err := callTool(tools, "terminal_report_file_transfer", context.Background(), fmt.Sprintf(`{"session_id":"SER-1","owner":"transfer-owner","transfer_id":%q,"type":"FILE_TRANSFER_PROGRESS","actor":"user","metadata":{"sent":622592,"total":1048576,"percent":59.4,"speed":850000}}`, transferID)); err != nil {
		t.Fatal(err)
	}
	result, err := callTool(tools, "terminal_session_events", context.Background(), `{"session_id":"SER-1","max_events":8}`)
	if err != nil {
		t.Fatal(err)
	}
	events := result["events"].([]sessionEventResult)
	if len(events) < 4 || events[len(events)-3].Type != string(session.EventSessionAttached) || events[len(events)-2].Type != string(session.EventLeaseAcquired) || events[len(events)-1].Type != string(session.EventFileTransferProgress) {
		t.Errorf("session events = %#v, want attached, lease acquired, and progress", events)
	}
	if events[len(events)-2].Metadata["transfer_id"] != transferID || events[len(events)-1].Metadata["transfer_id"] != transferID {
		t.Fatalf("file-transfer event IDs = %#v", events[len(events)-2:])
	}
	progress := events[len(events)-1]
	if progress.Metadata["sent"] != float64(622592) || progress.Metadata["total"] != float64(1048576) || progress.Metadata["percent"] != 59.4 || progress.Metadata["speed"] != float64(850000) {
		t.Errorf("progress metadata = %#v, want structured JSON fields", progress.Metadata)
	}
	if got := terminal.writtenData(); len(got) != 0 {
		t.Errorf("terminal bytes = %q, want events not to write terminal output", got)
	}
}

func TestTerminalToolsAcceptShortSessionReference(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeSession("opaque-session-id")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM8"}); err != nil {
		t.Fatalf("RegisterWithMetadata() error = %v", err)
	}
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)
	if _, err := callTool(tools, "terminal_write", context.Background(), `{"session_id":"SER-1","data":"status\n"}`); err != nil {
		t.Fatalf("terminal_write by reference error = %v", err)
	}
	if got := string(terminal.writtenData()); got != "status\n" {
		t.Errorf("reference write data = %q, want status newline", got)
	}
	closed, err := callTool(tools, "terminal_close", context.Background(), `{"session_id":"SER-1"}`)
	if err != nil {
		t.Fatalf("terminal_close by reference error = %v", err)
	}
	if got := closed["session_id"]; got != "opaque-session-id" {
		t.Errorf("close session_id = %v, want opaque-session-id", got)
	}
	if got := closed["session_ref"]; got != "SER-1" {
		t.Errorf("close session_ref = %v, want SER-1", got)
	}
}

func TestOpenSerialRejectsControlCharacterLabel(t *testing.T) {
	manager := session.NewManager()
	tools := newTestTools(t, manager, config.SerialSnapshot{}, nil)
	if _, err := callTool(tools, "terminal_open_serial", app.WithLocalOperator(t.Context()), `{"port":"COM8","label":"board\nleft"}`); !errors.Is(err, ErrInvalidSessionLabel) {
		t.Errorf("terminal_open_serial control label error = %v, want ErrInvalidSessionLabel", err)
	}
	if got := manager.ListInfo(); len(got) != 0 {
		t.Errorf("registered sessions after invalid label = %#v, want none", got)
	}
}

func TestTerminalListSerialPorts(t *testing.T) {
	tests := []struct {
		name      string
		ports     []serialtransport.Port
		listError error
		wantError string
	}{
		{name: "no ports"},
		{name: "one port", ports: []serialtransport.Port{{Name: "COM8"}}},
		{name: "multiple ports", ports: []serialtransport.Port{{Name: "COM3"}, {Name: "COM8"}}},
		{name: "enumeration failure", listError: errors.New("enumerator unavailable"), wantError: "enumerator unavailable"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := session.NewManager()
			tools := newTestToolsWithPortLister(t, manager, config.SerialSnapshot{}, nil, func() ([]serialtransport.Port, error) {
				return tt.ports, tt.listError
			})

			result, err := callTool(tools, "terminal_list_serial_ports", context.Background(), `{}`)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("terminal_list_serial_ports error = %v, want containing %q", err, tt.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("terminal_list_serial_ports error = %v", err)
			}
			wantPorts := tt.ports
			if wantPorts == nil {
				wantPorts = []serialtransport.Port{}
			}
			ports, ok := result["ports"].([]serialtransport.Port)
			if !ok || !reflect.DeepEqual(ports, wantPorts) {
				t.Errorf("ports = %#v, want %#v", result["ports"], wantPorts)
			}
			if tt.name == "no ports" {
				encoded, marshalErr := json.Marshal(result)
				if marshalErr != nil || string(encoded) != `{"ports":[]}` {
					t.Errorf("empty ports JSON = %q, %v; want {\"ports\":[]}", encoded, marshalErr)
				}
			}
			if sessions := manager.List(); len(sessions) != 0 {
				t.Errorf("manager sessions = %#v, want no sessions", sessions)
			}
		})
	}
}

func TestTerminalListSerialPortsSchema(t *testing.T) {
	tools := newTestTools(t, session.NewManager(), config.SerialSnapshot{}, nil)
	for _, candidate := range tools {
		if candidate.Name() != "terminal_list_serial_ports" {
			continue
		}
		schema := candidate.InputSchema()
		if schema.Type != "object" || len(schema.Properties) != 0 || len(schema.Required) != 0 {
			t.Errorf("terminal_list_serial_ports schema = %#v, want empty object", schema)
		}
		return
	}
	t.Fatal("terminal_list_serial_ports was not registered")
}

func TestFileTransferToolSchemasRequireIdentityAndReporterCapability(t *testing.T) {
	tools := newTestTools(t, session.NewManager(), config.SerialSnapshot{}, nil)
	wantRequired := map[string]map[string]bool{
		"terminal_wait_file_transfer":   {"transfer_id": true, "cursor": true},
		"terminal_report_file_transfer": {"session_id": true, "owner": true, "transfer_id": true, "type": true},
	}
	for _, candidate := range tools {
		want, ok := wantRequired[candidate.Name()]
		if !ok {
			continue
		}
		for _, field := range candidate.InputSchema().Required {
			delete(want, field)
		}
		if len(want) != 0 {
			t.Errorf("%s schema is missing required fields %#v", candidate.Name(), want)
		}
		delete(wantRequired, candidate.Name())
	}
	if len(wantRequired) != 0 {
		t.Fatalf("file-transfer tools were not registered: %#v", wantRequired)
	}
}

func TestTerminalListDevicesReturnsBestEffortSerialMetadata(t *testing.T) {
	store, err := device.LoadStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("LoadStateStore() error = %v", err)
	}
	registry, err := device.NewRegistryWithStateStore(device.ScannerFunc(func(context.Context) ([]device.Endpoint, error) {
		return []device.Endpoint{{
			Transport: "serial",
			Endpoint:  "COM6",
			Metadata: device.SerialMetadata{
				VID:          "0403",
				PID:          "6010",
				USBSerial:    "ABC123",
				Manufacturer: "FTDI",
				Product:      "FT232H",
				USBPath:      "PCIROOT(0)#USBROOT(0)#USB(2)",
			},
		}}, nil
	}), store)
	if err != nil {
		t.Fatalf("NewRegistry() error = %v", err)
	}
	defer registry.Close()
	if err := registry.Start(context.Background()); err != nil {
		t.Fatalf("Registry.Start() error = %v", err)
	}
	tools := newTestApplicationTools(t, app.Dependencies{Manager: session.NewManager(), Devices: registry})
	result, err := callTool(tools, "terminal_list_devices", context.Background(), `{}`)
	if err != nil {
		t.Fatalf("terminal_list_devices error = %v", err)
	}
	devices, ok := result["devices"].([]deviceResult)
	if result["scan_state"] != "current" || result["last_scan_at"] == "" {
		t.Fatalf("device scan health = %#v", result)
	}
	if !ok || len(devices) != 1 {
		t.Fatalf("devices = %#v, want one deviceResult", result["devices"])
	}
	got := devices[0]
	if got.VID != "0403" || got.PID != "6010" || got.USBSerial != "ABC123" || got.Manufacturer != "FTDI" || got.Product != "FT232H" || got.USBPath == "" {
		t.Errorf("device metadata = %#v, want complete metadata", got)
	}
	if !strings.HasPrefix(got.DeviceID, "dev_") || got.IdentityMethod != string(device.IdentityUSBSerial) || !got.Persistent {
		t.Errorf("device identity = %#v, want persistent USB serial identity", got)
	}
}

func newTestApplicationTools(t *testing.T, deps app.Dependencies) []tool.Tool {
	t.Helper()
	application, err := app.New(deps)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewTools(application)
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

func openFakeSerialSession(ctx context.Context, id string, _ serialtransport.Config) (session.Session, error) {
	terminal := newFakeSession(id)
	return terminal, terminal.Connect(ctx)
}

// newTestTools creates serial tools with in-memory config and a deterministic
// ID so Tool tests never open a physical serial port or write user config.
func newTestTools(t *testing.T, manager *session.Manager, file config.SerialSnapshot, factory app.SerialSessionOpener) []tool.Tool {
	return newTestToolsWithPortLister(t, manager, file, factory, func() ([]serialtransport.Port, error) {
		return nil, nil
	})
}

// newTestToolsWithPortLister adds a fake device enumerator so port-list tests
// remain deterministic without requiring a host serial device.
func newTestToolsWithPortLister(t *testing.T, manager *session.Manager, file config.SerialSnapshot, factory app.SerialSessionOpener, listPorts func() ([]serialtransport.Port, error)) []tool.Tool {
	t.Helper()
	if factory == nil {
		factory = openFakeSerialSession
	}
	tools := newTestApplicationTools(t, app.Dependencies{
		Manager: manager,
		Serial: app.SerialDependencies{
			ConfigPath:   func() (string, error) { return "test.toml", nil },
			LoadConfig:   func(string) (config.SerialSnapshot, error) { return file, nil },
			OpenSession:  factory,
			NewSessionID: func() (string, error) { return "session-1", nil },
		},
		ListSerialPorts: listPorts,
	})
	return tools
}

func callTool(tools []tool.Tool, name string, ctx context.Context, input string) (tool.Result, error) {
	for _, candidate := range tools {
		if candidate.Name() == name {
			return candidate.Call(app.WithLocalOperator(ctx), json.RawMessage(input))
		}
	}
	return nil, fmt.Errorf("test tool %q not found", name)
}

func findTool(t *testing.T, tools []tool.Tool, name string) tool.Tool {
	t.Helper()
	for _, candidate := range tools {
		if candidate.Name() == name {
			return candidate
		}
	}
	t.Fatalf("tool %q not found", name)
	return nil
}

// fakeSession records calls while implementing the same public lifecycle that
// terminal tools use through the Session interface.
type fakeSession struct {
	mu sync.Mutex

	id        string
	state     session.SessionState
	connected bool
	recent    []byte
	activity  []session.SessionEvent
	events    []session.Event
	written   []byte
	actors    []session.Actor
	writeErr  error
	closeErr  error
}

func newFakeSession(id string) *fakeSession {
	return &fakeSession{id: id, state: session.StateOpen}
}

func (s *fakeSession) ID() string {
	return s.id
}

func (s *fakeSession) State() session.SessionState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *fakeSession) Connect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connected = true
	s.state = session.StateOpen
	return nil
}

func (s *fakeSession) ReadOutput(ctx context.Context, next session.OutputCursor, maxBytes int) (session.OutputChunk, error) {
	if err := ctx.Err(); err != nil {
		return session.OutputChunk{}, err
	}
	return s.ReadRecent(maxBytes)
}

func (s *fakeSession) ReadRecent(maxBytes int) (session.OutputChunk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != session.StateOpen {
		return session.OutputChunk{}, session.ErrNotOpen
	}
	if maxBytes <= 0 {
		return session.OutputChunk{}, errors.New("invalid read limit")
	}
	data := append([]byte(nil), s.recent...)
	if len(data) > maxBytes {
		data = data[len(data)-maxBytes:]
	}
	return session.OutputChunk{Data: data, Next: session.OutputCursor(len(s.recent))}, nil
}

// ReadActivity returns already-recorded fake activity so Tool tests can verify
// cursor serialization without depending on a physical transport.
func (s *fakeSession) ReadActivity(ctx context.Context, next session.ActivityCursor, maxEvents int) (session.ActivityChunk, error) {
	if err := ctx.Err(); err != nil {
		return session.ActivityChunk{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != session.StateOpen {
		return session.ActivityChunk{}, session.ErrNotOpen
	}
	if maxEvents <= 0 {
		return session.ActivityChunk{}, session.ErrInvalidActivityReadLimit
	}
	if int(next) >= len(s.activity) {
		return session.ActivityChunk{}, io.EOF
	}
	end := min(len(s.activity), int(next)+maxEvents)
	events := append([]session.SessionEvent(nil), s.activity[next:end]...)
	return session.ActivityChunk{Events: events, Next: session.ActivityCursor(end)}, nil
}

// ReadRecentActivity snapshots fake activity with the same tail cursor rule as Core.
func (s *fakeSession) ReadRecentActivity(maxEvents int) (session.ActivityChunk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != session.StateOpen {
		return session.ActivityChunk{}, session.ErrNotOpen
	}
	if maxEvents <= 0 {
		return session.ActivityChunk{}, session.ErrInvalidActivityReadLimit
	}
	start := max(0, len(s.activity)-maxEvents)
	events := append([]session.SessionEvent(nil), s.activity[start:]...)
	return session.ActivityChunk{Events: events, Next: session.ActivityCursor(len(s.activity))}, nil
}

func (s *fakeSession) ReadEvents(ctx context.Context, next session.EventCursor, maxEvents int) (session.EventChunk, error) {
	if err := ctx.Err(); err != nil {
		return session.EventChunk{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if maxEvents <= 0 {
		return session.EventChunk{}, session.ErrInvalidEventReadLimit
	}
	if int(next) >= len(s.events) {
		return session.EventChunk{Next: session.EventCursor(len(s.events))}, nil
	}
	end := min(len(s.events), int(next)+maxEvents)
	return session.EventChunk{Events: append([]session.Event(nil), s.events[next:end]...), Next: session.EventCursor(end)}, nil
}

func (s *fakeSession) ReadRecentEvents(maxEvents int) (session.EventChunk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if maxEvents <= 0 {
		return session.EventChunk{}, session.ErrInvalidEventReadLimit
	}
	start := max(0, len(s.events)-maxEvents)
	return session.EventChunk{Events: append([]session.Event(nil), s.events[start:]...), Next: session.EventCursor(len(s.events))}, nil
}

func (s *fakeSession) PublishEvent(event session.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	event.ID = uint64(len(s.events))
	event.SessionID = s.id
	s.events = append(s.events, event)
}

func (s *fakeSession) Write(request session.WriteRequest) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != session.StateOpen {
		return 0, session.ErrNotOpen
	}
	if s.writeErr != nil {
		return 0, s.writeErr
	}
	s.actors = append(s.actors, request.Actor)
	s.written = append(s.written, request.Data...)
	s.activity = append(s.activity, session.SessionEvent{Timestamp: time.Now(), Actor: request.Actor, Operation: session.OperationWrite, Data: append([]byte(nil), request.Data...)})
	return len(request.Data), nil
}

func (s *fakeSession) Resize(uint16, uint16) error { return nil }

func (s *fakeSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = session.StateClosed
	return s.closeErr
}

func (s *fakeSession) writtenData() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.written...)
}

// writeActors returns the actor recorded for each fake Session write request.
func (s *fakeSession) writeActors() []session.Actor {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]session.Actor(nil), s.actors...)
}

var _ session.Session = (*fakeSession)(nil)

// waitingSession blocks cursor reads until a test publishes an output chunk or
// closes it. It makes timeout and cancellation tests independent of a real
// serial device and the Core reader goroutine.
type waitingSession struct {
	*fakeSession
	output    chan session.OutputChunk
	closed    chan struct{}
	closeOnce sync.Once
}

func newWaitingSession(id string) *waitingSession {
	return &waitingSession{
		fakeSession: newFakeSession(id),
		output:      make(chan session.OutputChunk, 4),
		closed:      make(chan struct{}),
	}
}

func (s *waitingSession) ReadOutput(ctx context.Context, _ session.OutputCursor, _ int) (session.OutputChunk, error) {
	select {
	case chunk := <-s.output:
		return chunk, nil
	case <-s.closed:
		return session.OutputChunk{}, io.EOF
	case <-ctx.Done():
		return session.OutputChunk{}, ctx.Err()
	}
}

func (s *waitingSession) Close() error {
	s.closeOnce.Do(func() { close(s.closed) })
	return s.fakeSession.Close()
}

func (s *waitingSession) emit(chunk session.OutputChunk) {
	s.output <- chunk
}

var _ session.Session = (*waitingSession)(nil)
