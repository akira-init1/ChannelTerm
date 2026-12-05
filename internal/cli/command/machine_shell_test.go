package command

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// Run the built command through the native shell so a prompt that consumes
// piped commands, an ANSI byte in JSON, or a lost exit code fails this test.
func TestMachineOutputThroughNativeShell(t *testing.T) {
	binary := os.Getenv("CHANNELTERM_TEST_CLI_BINARY")
	if binary == "" {
		t.Skip("set CHANNELTERM_TEST_CLI_BINARY to a compiled CLI")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("compiled CLI path must be absolute")
	}
	dir := t.TempDir()
	t.Setenv("CTERM_TEST_SETTINGS", filepath.Join(dir, "config.toml"))
	t.Setenv(config.HostConfigDirectoryEnv, filepath.Join(dir, "host"))
	t.Setenv(config.ChannelCatalogDirectoryEnv, filepath.Join(dir, "catalog"))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CTERM_TEST_OFFLINE", "http://"+listener.Addr().String()+"/mcp")
	listener.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `
$ErrorActionPreference = 'Continue'
$snapshot = '1d' | & $env:CHANNELTERM_TEST_CLI_BINARY ssh list --config $env:CTERM_TEST_SETTINGS --json
if ($LASTEXITCODE -ne 0) { exit 2 }
$text = 'q' | & $env:CHANNELTERM_TEST_CLI_BINARY ssh list --config $env:CTERM_TEST_SETTINGS --plain
if ($LASTEXITCODE -ne 0 -or ($text -join " ") -notmatch 'No saved SSH profiles' -or ($text -join " ") -match 'ChannelTerm:ssh>|\x1b') { exit 3 }
& $env:CHANNELTERM_TEST_CLI_BINARY session list --endpoint $env:CTERM_TEST_OFFLINE --json > offline.out 2> offline.err
if ($LASTEXITCODE -eq 0) { exit 4 }
$snapshot
`)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-ec", `
printf '1d\n' | "$CHANNELTERM_TEST_CLI_BINARY" ssh list --config "$CTERM_TEST_SETTINGS" --json
printf 'q\n' | "$CHANNELTERM_TEST_CLI_BINARY" ssh list --config "$CTERM_TEST_SETTINGS" --plain > plain.out
grep -q 'No saved SSH profiles' plain.out
if grep -q 'ChannelTerm:ssh>' plain.out || grep -q "$(printf '\033')" plain.out; then exit 3; fi
if "$CHANNELTERM_TEST_CLI_BINARY" session list --endpoint "$CTERM_TEST_OFFLINE" --json > offline.out 2> offline.err; then exit 4; fi
`)
	}
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		t.Fatalf("shell: %v (%v): %s", err, ctx.Err(), stderr.String())
	}
	var snapshot config.ProfileList[config.SSHConnection]
	if err = json.Unmarshal(stdout.Bytes(), &snapshot); err != nil || snapshot.SchemaVersion != 1 || len(snapshot.Connections) != 0 {
		t.Fatalf("unexpected JSON: %q (%v)", stdout.String(), err)
	}
	// Windows PowerShell redirection may create an empty UTF-16 BOM.
	offline, err := os.ReadFile(filepath.Join(dir, "offline.out"))
	if err != nil || len(bytes.TrimPrefix(offline, []byte{0xff, 0xfe})) != 0 {
		t.Fatalf("unexpected offline stdout: %q (%v)", offline, err)
	}
	diagnostic, err := os.ReadFile(filepath.Join(dir, "offline.err"))
	if err != nil || len(diagnostic) == 0 {
		t.Fatalf("missing offline diagnostic: %v", err)
	}
	if bytes.ContainsRune(stdout.Bytes(), 27) || strings.Contains(stdout.String(), "ChannelTerm:") {
		t.Fatal("human rendering on stdout")
	}
}
