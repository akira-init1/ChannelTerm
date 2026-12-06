package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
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
	if got := output.String(); !strings.Contains(got, "Host: Offline") || !strings.Contains(got, "COM9") {
		t.Errorf("offline list output = %q, want MCP offline and COM9", got)
	}
	if err := runListWithSources(context.Background(), []string{"--kind", "unknown"}, &output, sources); err == nil || !strings.Contains(err.Error(), "unsupported list kind") {
		t.Errorf("invalid kind error = %v, want unsupported list kind", err)
	}
}

func TestConnectionsPreserveSeparateProfileAndRegistrationIdentities(t *testing.T) {
	t.Setenv(config.ChannelCatalogDirectoryEnv, t.TempDir())
	catalog, err := config.DefaultChannelCatalog()
	if err != nil {
		t.Fatal(err)
	}
	channel, err := catalog.Create(t.Context(), "bench", "serial", "COM9", 0)
	if err != nil {
		t.Fatal(err)
	}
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
		return []mcpListedSession{
			{ID: "first-session", Generation: "generation-A", Reference: "SER-1", Endpoint: "COM9", Transport: "serial", State: "open"},
			{ID: "second-session", Generation: "generation-B", Reference: "SER-2", Endpoint: "COM9", Transport: "serial", State: "open"},
		}, nil
	}}
	var out bytes.Buffer
	err = showConnections(t.Context(), matrixConsole{out: &out}, nil, defaultMCPEndpoint, path, true, false, false, nil, nil, sources)
	if err != nil || strings.Count(out.String(), "COM9") != 6 {
		t.Fatal(err, out.String())
	}
	for _, want := range []string{"Serial: 1 discovered, 2 saved profiles", "SSH: 1 saved profiles | Channels: 1 saved | Sessions: 2", "first-session", "second-session", "first", "second", channel.ID, "tester@example.test:22", "SER-1", "SER-2", defaultMCPEndpoint} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, &out)
		}
	}
	sources.listSessions = func(context.Context, string) ([]mcpListedSession, error) { return nil, syscall.ECONNREFUSED }
	out.Reset()
	err = showConnections(t.Context(), matrixConsole{out: &out}, nil, defaultMCPEndpoint, path, false, false, false, nil, nil, sources)
	if err != nil || !strings.Contains(out.String(), "Host: Offline") || !strings.Contains(out.String(), "Channels: 1 saved | Sessions: Unknown") || !strings.Contains(out.String(), "bench") || strings.Contains(out.String(), defaultMCPEndpoint) {
		t.Fatal(err, out.String())
	}
	out.Reset()
	err = showConnections(t.Context(), matrixConsole{out: &out}, nil, defaultMCPEndpoint, path, false, false, false, map[string]bool{"serial": true}, map[string]bool{"channel": true}, sources)
	if err != nil || !strings.Contains(out.String(), "SSH: Not queried") || strings.Count(out.String(), "COM9") != 1 || !strings.Contains(out.String(), "bench") {
		t.Fatal(err, out.String())
	}
}

func TestDiscoverySelectionStartsDraftWithoutOpeningPort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	inputs := []string{"1i", "1", "n=bench", "a", "q"}
	var out bytes.Buffer
	c := matrixConsole{out: &out, prompt: func(_ context.Context, p string) (string, error) {
		if p == "ChannelTerm:details> " {
			t.Fatal("discovered port offered a Details page")
		}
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
	c.scanPorts = scan
	err := showProfileList(t.Context(), c, false, path, config.SerialStore(path), serialProfilePage, nil)
	list, readErr := config.SerialStore(path).List()
	if err != nil || readErr != nil || len(list.Connections) != 1 || list.Connections[0].Port != "COM9" || list.Connections[0].Name != "bench" || !strings.Contains(out.String(), "unknown operation") {
		t.Fatal(list, err, readErr, out.String())
	}
}

func TestDiscoveredPortBaudAndQuickConnect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv(config.ChannelCatalogDirectoryEnv, t.TempDir())
	first, second := serialtransport.Port{Name: "A"}, serialtransport.Port{Name: "B"}
	scans, opens := 0, 0
	var out bytes.Buffer
	inputs := []string{"1b", "0", "9600", "2a", "r", "1a", "1b=19200", "1e", "ESC", "q"}
	c := matrixConsole{out: &out,
		scanPorts: func(context.Context) ([]serialtransport.Port, error) {
			scans++
			switch scans {
			case 2:
				return []serialtransport.Port{second, first}, nil
			case 3:
				return []serialtransport.Port{second}, nil
			default:
				return []serialtransport.Port{first, second}, nil
			}
		},
		openDiscovered: func(_ context.Context, selected serialtransport.Port, draft config.SerialConnection, _ config.UserDefaults) error {
			opens++
			if selected != first || draft.Port != first.Name {
				t.Fatalf("opened wrong row: %+v, %+v", selected, draft)
			}
			if opens == 1 && (draft.BaudRate == nil || *draft.BaudRate != 9600) || opens == 2 && draft.BaudRate != nil {
				t.Fatalf("open %d: unexpected baud override %v", opens, draft.BaudRate)
			}
			return nil
		},
		prompt: func(_ context.Context, prompt string) (string, error) {
			if len(inputs) == 0 {
				t.Fatalf("unexpected prompt %s", prompt)
			}
			line := inputs[0]
			inputs = inputs[1:]
			switch line {
			case "0", "9600":
				if prompt != "New baud: " || !strings.Contains(out.String(), "Current baud: 115200") {
					t.Fatal(prompt, &out)
				}
			case "2a":
				if !strings.Contains(out.String(), "baud must be positive") || !strings.Contains(out.String(), "9600") {
					t.Fatal(&out)
				}
			case "ESC":
				if prompt != "ChannelTerm:serial:add> " || !strings.Contains(out.String(), "19200") {
					t.Fatal(prompt, &out)
				}
				out.Reset()
				return "", terminalinput.ErrPromptEscape
			case "q":
				if scans != 7 || !strings.Contains(out.String(), "[ChannelTerm] Serial Connections") || !strings.Contains(out.String(), "19200") {
					t.Fatalf("scans %d, output %s", scans, &out)
				}
			}
			return line, nil
		},
	}
	store := config.SerialStore(path)
	if err := showProfileList(t.Context(), c, false, path, store, serialProfilePage, nil); err != nil {
		t.Fatal(err)
	}
	list, err := store.List()
	if err != nil || len(list.Connections) != 0 || opens != 2 {
		t.Fatal(list, opens, err)
	}
}

func TestDiscoveredConnectionRejectsMissingOrReplacedPort(t *testing.T) {
	selected := serialtransport.Port{Name: "fixture", DeviceMetadata: serialtransport.DeviceMetadata{USBSerial: "original"}}
	for _, tc := range []struct {
		ports []serialtransport.Port
		want  string
	}{
		{nil, "no longer discovered"},
		{[]serialtransport.Port{{Name: "fixture", DeviceMetadata: serialtransport.DeviceMetadata{USBSerial: "replacement"}}}, "device changed"},
	} {
		open := discoveredOpener(nil, io.Discard, "", defaultMCPEndpoint, true, func(context.Context) ([]serialtransport.Port, error) { return tc.ports, nil })
		err := open(t.Context(), selected, config.SerialConnection{Port: selected.Name}, config.UserDefaults{})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("got %v, want %s", err, tc.want)
		}
	}
}

func TestGlobalDiscoveredPortOffersCreationWithoutInventingSSH(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	var out bytes.Buffer
	keys := []string{"1a", "n=discovered", "z-", "a", "q"}
	c := matrixConsole{out: &out, prompt: func(context.Context, string) (string, error) {
		if len(keys) == 0 {
			t.Fatal("unexpected prompt", &out)
		}
		if len(keys) == 5 {
			got := out.String()
			if !strings.Contains(got, "SSH: 0 saved profiles") || !strings.Contains(got, "a: Create profile") || strings.Contains(got, "Edit saved profile") {
				t.Fatal(got)
			}
		}
		next := keys[0]
		keys = keys[1:]
		return next, nil
	}}
	sources := listSources{listPorts: func() ([]serialtransport.Port, error) {
		return []serialtransport.Port{{Name: "COM9"}}, nil
	}}
	err := showConnections(t.Context(), c, nil, defaultMCPEndpoint, path, false, true, false, nil, map[string]bool{"device": true, "profile": true}, sources)
	list, readErr := config.SerialStore(path).List()
	if err != nil || readErr != nil || len(list.Connections) != 1 || list.Connections[0].Port != "COM9" || list.Connections[0].Name != "discovered" || list.Connections[0].Display.StatusBar == nil || *list.Connections[0].Display.StatusBar {
		t.Fatal(err, readErr, list, out.String())
	}
}

func TestEmptyHumanInventoriesExplainNextStep(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	t.Setenv(config.ChannelCatalogDirectoryEnv, t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, tc := range []struct {
		args    []string
		want    string
		wantAdd bool
	}{
		{[]string{"serial", "list", "--config", path, "--plain"}, "No saved Serial profiles", false},
		{[]string{"ssh", "list", "--config", path, "--plain"}, "No saved SSH profiles", true},
		{[]string{"channel", "list", "--plain"}, "No saved Channels", true},
		{[]string{"agent", "list", "--plain"}, "No registered Agents", true},
	} {
		var out bytes.Buffer
		err := Run(t.Context(), tc.args, nil, &out, io.Discard)
		if err != nil || !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), "Add") != tc.wantAdd || strings.Contains(out.String(), "No entries.") {
			t.Fatal(tc.args, err, out.String())
		}
	}
	got := sessionListPage(nil).Render(80, true)
	if !strings.Contains(got, "No active Sessions") || !strings.Contains(got, "Start a shared") || strings.Contains(got, "Release all") {
		t.Fatal(got)
	}
}

func TestSerialDiscoveryRefreshAndUnavailableScan(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	var out bytes.Buffer
	scans := 0
	c := matrixConsole{out: &out, scanPorts: func(context.Context) ([]serialtransport.Port, error) {
		scans++
		switch scans {
		case 1:
			return []serialtransport.Port{{Name: "fixture"}, {Name: "fixture"}}, nil
		case 2:
			return nil, nil
		default:
			return nil, errors.New("enumerator unavailable")
		}
	}, prompt: func(context.Context, string) (string, error) {
		if strings.Contains(out.String(), "Add") || scans < 3 && !strings.Contains(out.String(), "r: Refresh") {
			t.Fatal(out.String())
		}
		switch scans {
		case 1:
			if strings.Count(out.String(), "fixture") != 1 || !strings.Contains(out.String(), "(b) Baud") || strings.Contains(out.String(), "Delete all") {
				t.Fatal(out.String())
			}
		case 2:
			if !strings.Contains(out.String(), "No serial ports discovered") {
				t.Fatal(out.String())
			}
		case 3:
			if !strings.Contains(out.String(), "Refresh failed: enumerator unavailable") || !strings.Contains(out.String(), "List may be stale") || !strings.Contains(out.String(), "No serial ports discovered") {
				t.Fatal(out.String())
			}
			return "q", nil
		}
		out.Reset()
		return "r", nil
	}}
	if err := showProfileList(t.Context(), c, false, path, config.SerialStore(path), serialProfilePage, nil); err != nil {
		t.Fatal(err)
	}
}

func TestSerialScanFailureReturnsPartialPlainInventory(t *testing.T) {
	unavailable := errors.New("enumeration failed")
	path := filepath.Join(t.TempDir(), "config.toml")
	scan := func(context.Context) ([]serialtransport.Port, error) { return nil, unavailable }
	var out bytes.Buffer
	c := matrixConsole{out: &out, scanPorts: scan}
	if err := showProfileList(t.Context(), c, false, path, config.SerialStore(path), serialProfilePage, nil); !errors.Is(err, unavailable) || !strings.Contains(out.String(), "Serial discovery unavailable") {
		t.Fatal(err, out.String())
	}
	out.Reset()
	sources := listSources{listPorts: func() ([]serialtransport.Port, error) { return nil, unavailable }}
	if err := showConnections(t.Context(), c, nil, defaultMCPEndpoint, path, false, true, false, nil, map[string]bool{"device": true}, sources); !errors.Is(err, unavailable) || !strings.Contains(out.String(), "Unknown discovered") {
		t.Fatal(err, out.String())
	}
}
