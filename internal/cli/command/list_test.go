package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"syscall"

	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

func TestRunListHelpUsesCurrentSerialExample(t *testing.T) {
	sources := listSources{
		listProfiles: func(context.Context, string) ([]app.SerialProfileInfo, error) { return nil, nil },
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
	if strings.Contains(got, "serial or ssh") {
		t.Errorf("list help = %q, must not present unimplemented SSH as a current example", got)
	}
}

func TestRunListMergesLocalSessionIntoTargetRow(t *testing.T) {
	sources := listSources{
		listProfiles: func(context.Context, string) ([]app.SerialProfileInfo, error) {
			return []app.SerialProfileInfo{{Name: "board", Profile: config.SerialProfile{Port: "COM8", BaudRate: 115200}}}, nil
		},
		listPorts: func() ([]serialtransport.Port, error) {
			return []serialtransport.Port{{Name: "COM8"}}, nil
		},
		listSessions: func(context.Context, string) ([]mcpListedSession, error) {
			return []mcpListedSession{
				{ID: "serial-opaque", Reference: "SER-1", Generation: "registration-A", Transport: "serial", Endpoint: "COM8", State: "open"},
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
	if item.Reference != "COM8" || item.MCPReference != "SER-1" || item.SessionID != "serial-opaque" || item.Generation != "registration-A" {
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
		listProfiles: func(context.Context, string) ([]app.SerialProfileInfo, error) { return nil, nil },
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
	for _, want := range []string{"Endpoint", "COM9", "Session", "Found"} {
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
		listProfiles: func(context.Context, string) ([]app.SerialProfileInfo, error) { return nil, nil },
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
			if contains := strings.Contains(got, "Stable ID"); contains != tt.wantHeader {
				t.Errorf("long header presence = %t, want %t in %q", contains, tt.wantHeader, got)
			}
			if !tt.wantID {
				if !strings.Contains(got, "Endpoint") || !strings.Contains(got, "SER-1") || !strings.Contains(got, "open") {
					t.Errorf("compact list output = %q, want native target and short Session columns", got)
				}
			}
		})
	}
}

func TestRunListDoesNotMergeRemoteMCPSessionWithLocalPort(t *testing.T) {
	sources := listSources{
		listProfiles: func(context.Context, string) ([]app.SerialProfileInfo, error) { return nil, nil },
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

func TestRunListJSONSkipsExcludedLocalSources(t *testing.T) {
	localSourceCalled := false
	sources := listSources{
		listProfiles: func(context.Context, string) ([]app.SerialProfileInfo, error) {
			localSourceCalled = true
			return nil, errors.New("config source should not run")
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
	if item.Reference != "SSH-1" || item.SessionID != "ssh-opaque" || item.Transport != "ssh" || item.Occupancy != "owned by ChannelTerm" {
		t.Errorf("JSON item = %#v, want SSH short reference and canonical ID", item)
	}
}

func TestRunListKeepsLocalResultsWhenMCPIsOffline(t *testing.T) {
	sources := listSources{
		listProfiles: func(context.Context, string) ([]app.SerialProfileInfo, error) { return nil, nil },
		listPorts: func() ([]serialtransport.Port, error) {
			return []serialtransport.Port{{Name: "COM9"}}, nil
		},
		// This fake models an absent MCP server; list must remain useful for local hardware.
		listSessions: func(context.Context, string) ([]mcpListedSession, error) {
			return nil, syscall.ECONNREFUSED
		},
	}
	var output bytes.Buffer
	if err := runListWithSources(context.Background(), nil, &output, sources); err != nil {
		t.Fatalf("runListWithSources() error = %v", err)
	}
	if got := output.String(); !strings.Contains(got, "Host offline") || !strings.Contains(got, "COM9") {
		t.Errorf("offline list output = %q, want MCP offline and COM9", got)
	}
	if err := runListWithSources(context.Background(), []string{"--kind", "unknown"}, &output, sources); err == nil || !strings.Contains(err.Error(), "unsupported list kind") {
		t.Errorf("invalid kind error = %v, want unsupported list kind", err)
	}
}

func TestConnectionsPreserveSeparateProfileAndRegistrationIdentities(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	store := config.SerialStore(path)
	list, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first", "second"} {
		list, err = store.Create(t.Context(), list.Revision, config.SerialConnection{ProfileHeader: config.ProfileHeader{Name: name}, Port: "COM9"}, false)
		if err != nil {
			t.Fatal(err)
		}
	}
	ssh := config.SSHStore(path)
	sites, err := ssh.List()
	if err != nil {
		t.Fatal(err)
	}
	_, err = ssh.Create(t.Context(), sites.Revision, config.SSHConnection{ProfileHeader: config.ProfileHeader{Name: "login"}, Host: "example.test", User: "tester"}, false)
	if err != nil {
		t.Fatal(err)
	}
	sources := listSources{listPorts: func() ([]serialtransport.Port, error) { return []serialtransport.Port{{Name: "COM9"}}, nil }, listSessions: func(context.Context, string) ([]mcpListedSession, error) {
		return []mcpListedSession{{ID: "session-id", Generation: "exact-generation", Reference: "SER-1", Endpoint: "COM9", Transport: "serial", State: "open"}}, nil
	}}
	var out bytes.Buffer
	err = showConnections(t.Context(), matrixConsole{out: &out}, nil, defaultMCPEndpoint, path, true, false, false, nil, nil, sources)
	if err != nil || strings.Count(out.String(), "COM9") != 4 || !strings.Contains(out.String(), "tester@example.test:22") || !strings.Contains(out.String(), "SER-1") {
		t.Fatal(err, out.String())
	}
}

func TestDiscoverySelectionStartsDraftWithoutOpeningPort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	inputs := []string{"1i", "1", "n=bench", "a", "q"}
	var out bytes.Buffer
	c := matrixConsole{out: &out, prompt: func(context.Context, string) (string, error) {
		if len(inputs) == 0 {
			return "", io.EOF
		}
		v := inputs[0]
		inputs = inputs[1:]
		return v, nil
	}}
	scan := func(context.Context) ([]serialtransport.Port, error) {
		return []serialtransport.Port{{Name: "COM9", DeviceMetadata: serialtransport.DeviceMetadata{VID: "abcd"}}}, nil
	}
	err := showDiscoveredPorts(t.Context(), c, path, scan)
	list, readErr := config.SerialStore(path).List()
	if err != nil || readErr != nil || len(list.Connections) != 1 || list.Connections[0].Port != "COM9" || list.Connections[0].Name != "bench" || !strings.Contains(out.String(), "abcd") {
		t.Fatal(list, err, readErr, out.String())
	}
}
