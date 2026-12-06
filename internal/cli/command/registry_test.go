package command

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegistryCLIAndCustomMenu(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"XDG_CONFIG_HOME", "APPDATA", "USERPROFILE", "HOME", "PATH"} {
		t.Setenv(key, home)
	}
	runCLI := func(input string, ok bool, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		err := Run(t.Context(), args, strings.NewReader(input), &out, &out)
		if (err == nil) != ok {
			t.Fatalf("%v: %v\n%s", args, err, out.String())
		}
		return out.String()
	}
	dir := strings.TrimSpace(runCLI("", true, "registry", "path"))
	if !filepath.IsAbs(dir) {
		t.Fatal(dir)
	}
	if list := runCLI("", true, "registry", "list"); !strings.Contains(list, "(Built-in) Codex") {
		t.Fatal(list)
	}
	out := runCLI("a\nlocal-agent\nLocal Agent\nLocalCLI\nq\n", true, "init", "--mcp")
	if !strings.Contains(out, "Draft disabled") || !strings.Contains(out, "[A] Add custom agent") {
		t.Fatal(out)
	}
	runCLI("", false, "registry", "validate", "local-agent")
	path := filepath.Join(dir, "local-agent", "agent.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("LocalCLI")) || !bytes.Contains(data, []byte("Local Agent")) {
		t.Fatal(string(data))
	}
	data = bytes.Replace(data, []byte("\"draft\": true"), []byte("\"draft\": false"), 1)
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	runCLI("", true, "registry", "validate", "local-agent")
	if view := runCLI("2\n", true, "init", "--mcp-show", "local-agent"); !strings.Contains(view, "Transport: stdio") || !strings.Contains(view, "Local Agent") {
		t.Fatal(view)
	}
	if view := runCLI("l\nq\n", true, "init", "--mcp"); !strings.Contains(view, "Local Agent") {
		t.Fatal(view)
	}
	runCLI("", true, "registry", "export", "codex")
	path = filepath.Join(dir, "codex", "agent.json")
	if err = os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	runCLI("", false, "registry", "validate")
	runCLI("", false, "registry", "export", "codex")
	runCLI("n\n", false, "registry", "reset", "codex")
	if b, _ := os.ReadFile(path); string(b) != "{" {
		t.Fatal("cancelled reset mutated file")
	}
	runCLI("y\n", true, "registry", "reset", "codex")
	runCLI("", true, "registry", "validate")
	runCLI("", true, "registry", "add", "more")
	runCLI("", false, "registry", "add", "more")
}
