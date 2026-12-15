package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

func TestRunListHelpDescribesSerialAndSSHViews(t *testing.T) {
	sources := listSources{
		configPath:   func() (string, error) { return "config.toml", nil },
		loadConfig:   func(string) (config.File, error) { return config.File{}, nil },
		listPorts:    func() ([]serialtransport.Port, error) { return nil, nil },
		listSessions: func(context.Context, string) ([]mcpListedSession, error) { return nil, nil },
	}
	var output bytes.Buffer
	if err := runListWithSources(context.Background(), []string{"--help"}, &output, sources); err != nil {
		t.Fatalf("runListWithSources(--help) error = %v", err)
	}
	got := output.String()
	if !strings.Contains(got, "comma-separated transport names, for example serial") {
		t.Errorf("list help = %q, want current serial transport example", got)
	}
	if !strings.Contains(got, "--transport ssh") || !strings.Contains(got, "next login key") {
		t.Errorf("list help = %q, want the SSH target and key view", got)
	}
}

func TestRunListMergesLocalSessionIntoTargetRow(t *testing.T) {
	sources := listSources{
		configPath: func() (string, error) { return "config.toml", nil },
		loadConfig: func(string) (config.File, error) {
			return config.File{Serial: config.Serial{Profiles: map[string]config.SerialProfile{
				"board": {Port: "COM8", BaudRate: 115200},
			}}}, nil
		},
		listPorts: func() ([]serialtransport.Port, error) {
			return []serialtransport.Port{{Name: "COM8"}}, nil
		},
		listSessions: func(context.Context, string) ([]mcpListedSession, error) {
			return []mcpListedSession{
				{ID: "serial-opaque", Reference: "SER-1", Transport: "serial", Endpoint: "COM8", State: "open"},
				{ID: "ssh-opaque", Reference: "SSH-1", Transport: "ssh", Endpoint: "board.example:22", State: "open"},
			}, nil
		},
	}
	var output bytes.Buffer
	if err := runListWithSources(context.Background(), []string{"--transport", "serial", "--json"}, &output, sources); err != nil {
		t.Fatalf("runListWithSources() error = %v", err)
	}
	var report listReport
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, output.String())
	}
	if report.MCP.State != "online" || len(report.Items) != 1 {
		t.Fatalf("report = %#v, want one merged local target", report)
	}
	item := report.Items[0]
	if item.Reference != "COM8" || item.MCPReference != "SER-1" || item.SessionID != "serial-opaque" {
		t.Errorf("merged item = %#v, want target and MCP session references", item)
	}
	if item.Occupancy != "owned by ChannelTerm" || item.Source != "local+config+mcp" || item.Label != "board" {
		t.Errorf("merged item = %#v, want ownership and combined sources", item)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("encode report: %v", err)
	}
	if strings.Contains(string(encoded), "ssh-opaque") || strings.Contains(string(encoded), "board.example") {
		t.Errorf("serial-filtered report = %s, must not contain SSH session", encoded)
	}
}

func TestRunListShowsSessionLeaseOccupancy(t *testing.T) {
	sources := listSources{
		configPath:   func() (string, error) { return "config.toml", nil },
		loadConfig:   func(string) (config.File, error) { return config.File{}, nil },
		listPorts:    func() ([]serialtransport.Port, error) { return nil, nil },
		listProfiles: func(context.Context, string) ([]app.SerialProfileInfo, error) { return nil, nil },
		listSessions: func(context.Context, string) ([]mcpListedSession, error) {
			return []mcpListedSession{{ID: "session-id", Reference: "SER-1", Transport: "serial", Endpoint: "COM8", State: "open", Lease: &mcpSessionLease{Type: "file-transfer", State: "active"}}}, nil
		},
	}
	var output bytes.Buffer
	if err := runListWithSources(context.Background(), []string{"--kind", "session", "--json"}, &output, sources); err != nil {
		t.Fatalf("runListWithSources() error = %v", err)
	}
	var report listReport
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatalf("decode JSON output: %v", err)
	}
	if len(report.Items) != 1 || report.Items[0].Occupancy != "locked by file-transfer" {
		t.Errorf("list report = %#v, want file-transfer occupancy", report.Items)
	}
}

func TestRunListRendersNativeTargetWithoutMCP(t *testing.T) {
	sources := listSources{
		configPath: func() (string, error) { return "config.toml", nil },
		loadConfig: func(string) (config.File, error) { return config.File{}, nil },
		listPorts: func() ([]serialtransport.Port, error) {
			return []serialtransport.Port{{Name: "COM9"}}, nil
		},
		listSessions: func(context.Context, string) ([]mcpListedSession, error) {
			t.Fatal("--no-mcp must skip session discovery")
			return nil, nil
		},
	}
	var output bytes.Buffer
	if err := runListWithSources(context.Background(), []string{"--kind", "device", "--no-mcp"}, &output, sources); err != nil {
		t.Fatalf("runListWithSources() error = %v", err)
	}
	got := output.String()
	for _, want := range []string{"TARGET", "COM9", "SESSION", "-"} {
		if !strings.Contains(got, want) {
			t.Errorf("list output = %q, want %q", got, want)
		}
	}
	for _, unwanted := range []string{"SER-COM9", "REF", "TRANSPORT", "SOURCE"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("compact list output = %q, must not contain %q", got, unwanted)
		}
	}
}

func TestRunListLongFormatControlsFullSessionID(t *testing.T) {
	sources := listSources{
		configPath: func() (string, error) { return "config.toml", nil },
		loadConfig: func(string) (config.File, error) { return config.File{}, nil },
		listPorts: func() ([]serialtransport.Port, error) {
			return []serialtransport.Port{{Name: "COM8"}}, nil
		},
		listSessions: func(context.Context, string) ([]mcpListedSession, error) {
			return []mcpListedSession{{ID: "0123456789abcdef", Reference: "SER-1", Transport: "serial", Endpoint: "COM8", State: "open"}}, nil
		},
	}
	for _, tt := range []struct {
		name       string
		args       []string
		wantID     bool
		wantHeader bool
	}{
		{name: "compact", wantID: false, wantHeader: false},
		{name: "short long", args: []string{"-l"}, wantID: true, wantHeader: true},
		{name: "long", args: []string{"--long"}, wantID: true, wantHeader: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			if err := runListWithSources(context.Background(), tt.args, &output, sources); err != nil {
				t.Fatalf("runListWithSources() error = %v", err)
			}
			got := output.String()
			if contains := strings.Contains(got, "0123456789abcdef"); contains != tt.wantID {
				t.Errorf("session ID presence = %t, want %t in %q", contains, tt.wantID, got)
			}
			if contains := strings.Contains(got, "SESSION ID"); contains != tt.wantHeader {
				t.Errorf("long header presence = %t, want %t in %q", contains, tt.wantHeader, got)
			}
			if !tt.wantID {
				if !strings.Contains(got, "TARGET") || !strings.Contains(got, "SER-1 (open)") {
					t.Errorf("compact list output = %q, want native target and short Session columns", got)
				}
			}
		})
	}
}

func TestRunListDoesNotMergeRemoteMCPSessionWithLocalPort(t *testing.T) {
	sources := listSources{
		configPath: func() (string, error) { return "config.toml", nil },
		loadConfig: func(string) (config.File, error) { return config.File{}, nil },
		listPorts: func() ([]serialtransport.Port, error) {
			return []serialtransport.Port{{Name: "COM8"}}, nil
		},
		listSessions: func(context.Context, string) ([]mcpListedSession, error) {
			return []mcpListedSession{{ID: "remote-id", Reference: "SER-1", Transport: "serial", Endpoint: "COM8", State: "open"}}, nil
		},
	}
	var output bytes.Buffer
	if err := runListWithSources(context.Background(), []string{"--endpoint", "http://mcp.example.test/mcp", "--json"}, &output, sources); err != nil {
		t.Fatalf("runListWithSources() error = %v", err)
	}
	var report listReport
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, output.String())
	}
	if len(report.Items) != 2 {
		t.Fatalf("report = %#v, want local device and remote MCP session", report)
	}
}

func TestRunListSSHSessionSkipsSerialSources(t *testing.T) {
	localSourceCalled := false
	sources := listSources{
		configPath: func() (string, error) { return "config.toml", nil },
		loadConfig: func(string) (config.File, error) {
			return config.File{}, nil
		},
		listPorts: func() ([]serialtransport.Port, error) {
			localSourceCalled = true
			return nil, errors.New("port source should not run")
		},
		listSessions: func(context.Context, string) ([]mcpListedSession, error) {
			return []mcpListedSession{{ID: "ssh-opaque", Reference: "SSH-1", Transport: "ssh", Endpoint: "board.example:22", State: "open", Label: "board"}}, nil
		},
	}
	var output bytes.Buffer
	if err := runListWithSources(context.Background(), []string{"--kind", "session", "--transport", "ssh", "--json"}, &output, sources); err != nil {
		t.Fatalf("runListWithSources() error = %v", err)
	}
	if localSourceCalled {
		t.Error("SSH session filter invoked a local serial source")
	}
	var report listReport
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, output.String())
	}
	if report.MCP.State != "online" || len(report.Items) != 1 {
		t.Fatalf("report = %#v, want online with one SSH session", report)
	}
	item := report.Items[0]
	if item.Reference != "SSH-1" || item.SessionID != "ssh-opaque" || item.Transport != "ssh" || item.Occupancy != "owned by ChannelTerm" || item.SSHKey != config.DefaultSSHIdentity {
		t.Errorf("JSON item = %#v, want SSH short reference and canonical ID", item)
	}
}

func TestSSHListConfiguredAndSharedTargets(t *testing.T) {
	const saved = "root@[::1]:2222"
	const shared = "root@board:2222"
	const otherPort = "root@board:22"
	const otherUser = "Root@board:2222"
	path := filepath.Join(t.TempDir(), "config.toml")
	settings := "[ssh.bindings]\n'" + saved + "' = 'ipv6_key'\n'" + shared + "' = 'vendor_key'\n"
	if err := os.WriteFile(path, []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	sources := listSources{
		configPath: func() (string, error) { t.Fatal("ignored --config"); return "", nil },
		loadConfig: config.Load,
		listPorts:  func() ([]serialtransport.Port, error) { t.Fatal("scanned serial ports"); return nil, nil },
		listSessions: func(context.Context, string) ([]mcpListedSession, error) {
			return []mcpListedSession{
				{Transport: "ssh", Endpoint: shared, Reference: "SSH-1", ID: "id-1", State: "open"},
				{Transport: "ssh", Endpoint: otherPort}, {Transport: "ssh", Endpoint: otherUser},
				{Transport: "serial", Endpoint: "COM8"},
			}, nil
		},
	}
	run := func(flags ...string) string {
		t.Helper()
		var out bytes.Buffer
		args := append([]string{"--transport", "ssh", "--config", path}, flags...)
		if err := runListWithSources(context.Background(), args, &out, sources); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	rows := strings.Split(strings.TrimSpace(run()), "\n")
	wants := [][]string{{"SSH", "TARGET", "KEY"}, {otherUser, config.DefaultSSHIdentity}, {saved, "ipv6_key"}, {otherPort, config.DefaultSSHIdentity}, {shared, "vendor_key"}}
	if len(rows) != len(wants)+1 {
		t.Fatalf("unexpected compact rows: %q", rows)
	}
	for i, want := range wants {
		if !slices.Equal(strings.Fields(rows[i+1]), want) {
			t.Errorf("row %d = %q, want %v", i, rows[i+1], want)
		}
	}
	if long := run("--long"); !strings.Contains(long, "id-1") || !strings.Contains(long, "vendor_key") || !strings.Contains(long, "SSH-1") {
		t.Errorf("long output missing session details or key: %q", long)
	}
	var report listReport
	if err := json.Unmarshal([]byte(run("--json")), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 4 || report.Items[3].SessionID != "id-1" || report.Items[3].SSHKey != "vendor_key" || report.Items[3].Source != "config+mcp" {
		t.Fatalf("unexpected merged JSON: %+v", report.Items)
	}
	if live := run("--kind", "session"); strings.Contains(live, saved) || !strings.Contains(live, "vendor_key") {
		t.Errorf("wrong session selection: %q", live)
	}
	sources.listSessions = func(context.Context, string) ([]mcpListedSession, error) { return nil, errors.New("offline") }
	for _, flags := range [][]string{nil, {"--no-mcp"}, {"--kind", "profile"}} {
		got := run(flags...)
		if !strings.Contains(got, saved) || !strings.Contains(got, shared) || strings.Contains(got, otherUser) {
			t.Errorf("saved bindings for %v: %q", flags, got)
		}
	}
	if err := os.WriteFile(path, []byte("invalid ["), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runListWithSources(context.Background(), []string{"--transport", "ssh", "--no-mcp", "--config", path}, &bytes.Buffer{}, sources); err == nil {
		t.Fatal("ignored malformed config")
	}
}

func TestSSHListReportsInvalidBindingsAndPrintsValidRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	settings := "[ssh.bindings]\n'root@board:022' = 'wrong'\n'root@board:22' = 'correct'\n'root@bad' = 'bad'\n"
	if err := os.WriteFile(path, []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := runList(context.Background(), []string{"--transport", "ssh", "--config", path, "--no-mcp", "--json"}, &out)
	if err == nil || !strings.Contains(err.Error(), "root@board:22") || !strings.Contains(err.Error(), "port") {
		t.Fatalf("missing binding diagnostics: %v", err)
	}
	var report listReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 || report.Items[0].SSHKey != "correct" {
		t.Fatalf("unexpected targets: %+v", report.Items)
	}
}

func TestRunListKeepsLocalResultsWhenMCPIsOffline(t *testing.T) {
	sources := listSources{
		configPath: func() (string, error) { return "config.toml", nil },
		loadConfig: func(string) (config.File, error) { return config.File{}, nil },
		listPorts: func() ([]serialtransport.Port, error) {
			return []serialtransport.Port{{Name: "COM9"}}, nil
		},
		// This fake models an absent MCP server; list must remain useful for local hardware.
		listSessions: func(context.Context, string) ([]mcpListedSession, error) {
			return nil, errors.New("connection refused")
		},
	}
	var output bytes.Buffer
	if err := runListWithSources(context.Background(), nil, &output, sources); err != nil {
		t.Fatalf("runListWithSources() error = %v", err)
	}
	if got := output.String(); !strings.Contains(got, "MCP: offline") || !strings.Contains(got, "COM9") {
		t.Errorf("offline list output = %q, want MCP offline and COM9", got)
	}
	if err := runListWithSources(context.Background(), []string{"--kind", "unknown"}, &output, sources); err == nil || !strings.Contains(err.Error(), "unsupported list kind") {
		t.Errorf("invalid kind error = %v, want unsupported list kind", err)
	}
}

func TestSerialOverviewReadOnly(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(key, home)
	}
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	none := func(context.Context) ([]serialtransport.Port, error) { return nil, nil }
	if err := runSerialOverview(context.Background(), &out, none); err != nil ||
		!strings.Contains(out.String(), "No serial ports detected.") || !strings.Contains(out.String(), "No saved serial profiles.") {
		t.Fatalf("empty overview = %q, %v", out.String(), err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("overview created configuration: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const legacy = "[serial]\ndefault = 'lab'\n[serial.profiles.lab]\nport = 'COM8'\nbaud = 9600\n[serial.profiles.backup]\nport = 'COM9'\n"
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err = runSerialOverview(context.Background(), &out, func(context.Context) ([]serialtransport.Port, error) {
		return []serialtransport.Port{{Name: "COM8"}, {Name: "COM10"}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{"Detected ports: COM8, COM10", "PROFILE PORT BAUD backup COM9 115200 lab COM8 9600", "serial.default is ignored", "serial --profile NAME"} {
		if !strings.Contains(got, want) {
			t.Errorf("overview %q missing %q", got, want)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != legacy {
		t.Fatalf("legacy file changed: %q, %v", data, err)
	}
	if got := serialDisplayValue("lab\x1b[2J\n"); strings.ContainsAny(got, "\x1b\n") {
		t.Errorf("unsafe profile name: %q", got)
	}
	out.Reset()
	if err := os.WriteFile(path, []byte("[broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runSerialOverview(context.Background(), &out, none); err == nil || out.Len() != 0 {
		t.Fatalf("invalid config: %q, %v", out.String(), err)
	}
}

func TestSerialListLocalPortNames(t *testing.T) {
	scanErr := errors.New("enumeration failed")
	for _, tc := range []struct {
		name  string
		ports []serialtransport.Port
		err   error
		want  string
	}{
		{"ports", []serialtransport.Port{{Name: "COM8"}, {Name: "COM12"}}, nil, "COM8\nCOM12\n"},
		{"none", nil, nil, "No serial ports detected.\n"},
		{"failure", nil, scanErr, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			err := runSerialPortList(context.Background(), nil, &output, func(context.Context) ([]serialtransport.Port, error) { return tc.ports, tc.err })
			if !errors.Is(err, tc.err) || output.String() != tc.want {
				t.Fatalf("output=%q, err=%v; want %q, %v", output.String(), err, tc.want, tc.err)
			}
		})
	}
}
