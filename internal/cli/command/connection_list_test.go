package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muesli/termenv"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

func isolateOverview(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(key, home)
	}
	t.Setenv(httpAuthTokenEnvVar, "")
}

func TestSSHOverviewDispatch(t *testing.T) {
	isolateOverview(t)
	for _, args := range [][]string{{"ssh"}, {"ssh", "list"}} {
		var out bytes.Buffer
		if err := Run(context.Background(), args, strings.NewReader(""), &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"SSH Targets", "0 known", "Shared sessions unavailable", "cterm ssh USER@HOST"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("%v missing %q in %q", args, want, out.String())
			}
		}
		if strings.Contains(out.String(), "0 active") || strings.Contains(out.String(), "\x1b") {
			t.Fatal(out.String())
		}
		if !strings.HasSuffix(out.String(), "\n\n Connect    cterm ssh USER@HOST\n\n") {
			t.Fatalf("single hint spacing: %q", out.String())
		}
	}
	path, err := config.DefaultHTTPAuthTokenPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discovery created configuration directory: %v", err)
	}
	var out bytes.Buffer
	if err := Run(context.Background(), []string{"ssh", "list", "--help"}, nil, &out, io.Discard); err != nil || !strings.Contains(out.String(), "ssh [list]") {
		t.Fatalf("help: %q, %v", out.String(), err)
	}
	if err := Run(context.Background(), []string{"ssh", "list", "user@host"}, nil, &out, io.Discard); err == nil || !strings.Contains(err.Error(), "unexpected ssh list argument") {
		t.Fatalf("unexpected arguments: %v", err)
	}
}

func TestOverviewGuideSeparatesShellCommands(t *testing.T) {
	table := overviewTable{
		title: "SSH Targets", summary: "1 active / 1 known",
		headers: []string{"SESSION", "ALIAS", "TARGET"},
		rows:    [][]string{{"SSH-1", "devkit", "root@board:22"}},
		connect: "cterm ssh USER@HOST", attach: "cterm attach SSH-1",
	}
	got := table.render(false, false, 80)
	if !strings.HasPrefix(got, "  ╭─ SSH Targets") ||
		!strings.Contains(got, "\n  │  SESSION") ||
		!strings.Contains(got, "\n  │  SSH-1") ||
		!strings.HasSuffix(got, "\n  │\n  │  Connect    cterm ssh USER@HOST\n  ╰─ Attach     cterm attach SSH-1\n\n") ||
		strings.Contains(got, "\x1b") {
		t.Fatalf("unexpected guide without color: %q", got)
	}
	table.attach = ""
	if got := table.render(false, false, 44); !strings.HasSuffix(got, "\n  ╰─ Connect    cterm ssh USER@HOST\n\n") {
		t.Fatalf("single hint must close the guide: %q", got)
	}
	for _, columns := range []int{0, 43} {
		if got := table.render(false, false, columns); strings.ContainsAny(got, "╭│╰") || !strings.HasPrefix(got, "\n SSH Targets") {
			t.Fatalf("unexpected guide at width %d: %q", columns, got)
		}
	}
}

func TestSSHOverviewSharedAndSaved(t *testing.T) {
	bindings := map[string]string{"lab@192.0.2.3:22": "board", "dev@[2001:db8::1]:2222": "lab"}
	sources := listSources{
		configPath: func() (string, error) { return "config.toml", nil },
		loadConfig: func(string) (config.File, error) { return config.File{SSH: config.SSH{Bindings: bindings}}, nil },
		listSessions: func(_ context.Context, endpoint string) ([]mcpListedSession, error) {
			if endpoint != defaultMCPEndpoint {
				t.Fatal(endpoint)
			}
			return []mcpListedSession{
				{Transport: "ssh", Endpoint: "lab@192.0.2.3:22", Reference: "SSH-1", State: "open", Label: "imx6ull"},
				{Transport: "ssh", Endpoint: "root@192.0.2.4:22", Reference: "SSH-2", State: "open"},
				{Transport: "ssh", Endpoint: "dev@[2001:db8::1]:2222", Reference: "SSH-3", State: "closed"},
				{Transport: "serial", Endpoint: "COM4", Reference: "SER-1", State: "open"},
			}, nil
		},
	}
	var out bytes.Buffer
	if err := runSSHOverview(context.Background(), &out, sources); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "\n\n Connect    cterm ssh dev@[2001:db8::1] -p 2222\n Attach     cterm attach SSH-1\n\n") {
		t.Fatalf("paired hint spacing: %q", out.String())
	}
	got := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{"2 active / 3 known SESSION ALIAS STATE TARGET KEY",
		"SSH-1 imx6ull Open lab@192.0.2.3:22 board SSH-2 - Open root@192.0.2.4:22 default - - Saved dev@[2001:db8::1]:2222 lab",
		"Connect cterm ssh dev@[2001:db8::1] -p 2222 Attach cterm attach SSH-1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	bindings["bad"] = "broken"
	out.Reset()
	if err := runSSHOverview(context.Background(), &out, sources); err == nil || !strings.Contains(out.String(), "SSH-1") || strings.Contains(out.String(), "broken") {
		t.Fatalf("partial inventory: %q, %v", out.String(), err)
	}
	out.Reset()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runSSHOverview(ctx, &out, sources); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatalf("cancelled inventory: %q, %v", out.String(), err)
	}
}

func TestSerialOverviewSharedProfilesAndMetadata(t *testing.T) {
	file := config.File{Serial: config.Serial{Profiles: map[string]config.SerialProfile{
		"boot": {Port: "COM8", BaudRate: 9600}, "ＤＥＶ": {Port: "COM8", BaudRate: 115200},
	}}}
	ports := []serialtransport.Port{
		{Name: "COM4", DeviceMetadata: serialtransport.DeviceMetadata{Product: "USB-SERIAL CH340", VID: "1a86", PID: "7523"}},
		{Name: "COM8"}, {Name: "COM9"},
	}
	sessions := []mcpListedSession{
		{Transport: "serial", Endpoint: "COM4", State: "closed", Reference: "SER-3"},
		{Transport: "serial", Endpoint: "COM8", State: "open", Reference: "SER-1"},
		{Transport: "serial", Endpoint: "COM9", State: "open", Reference: "SER-2", Label: "lab\x1b[2J"},
	}
	table, err := serialOverview(ports, file, sessions)
	if err != nil {
		t.Fatal(err)
	}
	plain := table.render(false, false, 0)
	if !strings.HasSuffix(plain, "\n\n Connect    cterm serial COM4\n Attach     cterm attach SER-1\n\n") {
		t.Fatalf("serial hint spacing: %q", plain)
	}
	got := strings.Join(strings.Fields(plain), " ")
	for _, want := range []string{"3 detected", "COM4 USB-SERIAL CH340 1A86:7523 - - -", "COM8 - - boot 9600 SER-1 COM8 - - ＤＥＶ 115200 SER-1", "Connect cterm serial COM4 Attach cterm attach SER-1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if strings.ContainsAny(plain, "\x1b") || !strings.Contains(plain, "lab\\x1b[2J") {
		t.Fatalf("unescaped metadata: %q", plain)
	}
	var widths []int
	for _, line := range strings.Split(plain, "\n") {
		if before, _, ok := strings.Cut(line, "SER-1"); ok && strings.Contains(line, "COM8") {
			widths = append(widths, termenv.String(before).Width())
		}
	}
	if len(widths) != 2 || widths[0] != widths[1] {
		t.Fatalf("unaligned columns: %q", plain)
	}
	for _, line := range strings.Split(table.render(false, false, 70), "\n") {
		if termenv.String(line).Width() > 70 {
			t.Fatalf("expected compact spacing: %q", line)
		}
	}
	colored := table.render(true, false, 0)
	if !strings.Contains(colored, "\x1b[94mSER-1\x1b[0m") || !strings.Contains(colored, "\x1b[93mＤＥＶ\x1b[0m") {
		t.Fatal(colored)
	}
}
