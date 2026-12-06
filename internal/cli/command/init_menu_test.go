package command

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	initmcp "github.com/akira-init1/ChannelTerm/internal/init/mcp"
)

// Run actual child processes for PATH, version, help and passive readback.
// Their manifest argv select the existing registration test helper.
func TestSetupMenuSelectionAndSideEffects(t *testing.T) {
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	dir := t.TempDir()
	for _, key := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME", "USERPROFILE", config.HostConfigDirectoryEnv} {
		t.Setenv(key, dir)
	}
	t.Setenv("PATH", dir)
	log := filepath.Join(dir, "operations")
	entry := filepath.Join(dir, "registration")
	t.Setenv("CHANNELTERM_TEST_REGISTRATION_LOG", log)
	t.Setenv("CHANNELTERM_TEST_REGISTRATION_PATH", entry)
	products, err := initmcp.Products()
	if err != nil {
		t.Fatal(err)
	}
	var p initmcp.Product
	for _, product := range products {
		if product.ID == "codex" {
			p = product
		}
	}
	helper := func(args ...string) []string {
		return append([]string{"-test.run=^TestAgentRegistrationCLIHelper$", "--"}, args...)
	}
	p.Name = "Workbench"
	p.Executable = "workbench"
	p.Commands = map[string][]string{
		"version":        helper("version"),
		"capability":     helper("help"),
		"registerBearer": helper("add", "{{name}}", "{{url}}", "{{token_env}}"),
		"status":         helper("status"),
		"probe":          helper("probe"),
	}
	p.Status.Match = map[string]any{"url": "{{url}}", "variable": "{{token_env}}"}
	p.Status.BearerMatch = nil
	broken := p
	broken.ID, broken.Executable, broken.Name = "broken", "broken", "Broken"
	broken.CapabilityIncludes = []string{"missing-flag"}
	unknown := p
	unknown.ID, unknown.Executable, unknown.Name = "mystery", "mystery", "Mystery"
	unknown.Commands = map[string][]string{"version": helper("unknown")}
	unknown.Stdio = "unsupported"
	absent := initmcp.Product{ID: "absent", Name: "Absent", Executable: "absent"}
	other := p
	other.ID, other.Executable, other.Name = "second", "second", "Second"
	adapter := &fakeInitAdapter{id: "codex", example: "stdio-example", install: initmcp.InstallResult{Path: "fixture"}}
	run := func(input string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		err := runSetupMenu(t.Context(), strings.NewReader(input), &out, "", "", []initmcp.Product{absent, p, broken, unknown, other}, []initmcp.Adapter{adapter})
		return out.String(), err
	}
	check := func(output string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(output, want) {
				t.Fatalf("missing %q in %s", want, output)
			}
		}
	}
	output, err := run("m\n1\n2\nb\nl\nq\n")
	if err != nil {
		t.Fatal(err)
	}
	check(output, "No supported agents found in PATH", "All supported agents", "Not found", "channelterm agent add", "Arguments:", "Unknown", "N/A")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{p.Executable, broken.Executable, unknown.Executable, other.Executable} {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if err := os.Link(exe, filepath.Join(dir, name)); err != nil {
			data, err := os.ReadFile(exe)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), data, 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	output, err = run("invalid\nl\n2a\nb\n1a\ninvalid\nn\n1a\n")
	if err != nil {
		t.Fatal(err)
	}
	check(output, "Workbench", "[1a] Auto", "[1b] Auto", "Incompatible", "[2a] Manual", "Mystery", "[3a] Manual", "N/A", "[B] Back", "Choose a displayed cell", "Initialize? [Y/n]", "Manual MCP configuration")
	if _, err := os.Stat(entry); !os.IsNotExist(err) {
		t.Fatal("registration side effect", err)
	}
	operations, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range strings.Fields(string(operations)) {
		if op != "help" && op != "version" && op != "unknown" {
			t.Fatal("unexpected discovery operation", op)
		}
	}
	if adapter.installs != 0 {
		t.Fatal("cancelled install")
	}
	if _, err := os.Stat(filepath.Join(dir, "channelterm", "agent-credentials")); !os.IsNotExist(err) {
		t.Fatal("credentials created before confirmation")
	}
	output, err = run("1b\ny\n")
	if err != nil || adapter.installs != 1 {
		t.Fatal(output, err)
	}
	check(output, "verified local stdio registration", "Live MCP connection has not been tested")
	t.Setenv("CHANNELTERM_TEST_REGISTRATION_FAIL", "1")
	output, err = run("1a\ny\n")
	if err == nil {
		t.Fatal("failed registration succeeded", output)
	}
	check(output, "Manual configuration follows", "channelterm agent add")
	t.Setenv("CHANNELTERM_TEST_REGISTRATION_FAIL", "")
	t.Setenv("CHANNELTERM_TEST_REGISTRATION_SKIP_WRITE", "1")
	output, err = run("1a\ny\n")
	if err == nil || !strings.Contains(err.Error(), "could not be verified") {
		t.Fatal("unverified add reported success", output, err)
	}
	t.Setenv("CHANNELTERM_TEST_REGISTRATION_SKIP_WRITE", "")
	// Two confirmed setups for the same product must converge on one identity.
	type result struct {
		output string
		err    error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			out, err := run("1a\ny\n")
			results <- result{out, err}
		}()
	}
	created := 0
	for range 2 {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		if strings.Contains(r.output, "Private credential file:") {
			created++
		}
	}
	if created != 1 {
		t.Fatal("new credential files", created)
	}
	store, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	identities, err := store.Agents()
	if err != nil || len(identities) != 1 || identities[0].Type != p.ID {
		t.Fatal("unexpected identities after setup", identities, err)
	}
	output, err = run("1a\n\n")
	if err != nil {
		t.Fatal(output, err)
	}
	check(output, "matching local registration verified")
}
