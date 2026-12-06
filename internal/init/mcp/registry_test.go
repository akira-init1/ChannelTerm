package mcp

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCLIRegistryEmbedsDefinitionsAndSchemaOnly(t *testing.T) {
	products, err := Products()
	if err != nil || len(products) == 0 {
		t.Fatal(products, err)
	}
	want := map[string]bool{"registry/schema.json": true}
	for _, p := range products {
		path := "registry/" + p.ID + "/agent.json"
		if want[path] {
			t.Fatal("duplicate product", p.ID)
		}
		want[path] = true
		if p.Stdio == "adapter" && p.Repair == nil {
			t.Fatal("missing adapter", p.ID)
		}
	}
	err = fs.WalkDir(manifests, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			if !want[path] {
				t.Errorf("unexpected CLI resource %s", path)
			}
			delete(want, path)
		}
		return nil
	})
	if err != nil || len(want) != 0 {
		t.Fatal(want, err)
	}
}

func TestVersionedStdioSetupUsesReviewedSectionAndLocation(t *testing.T) {
	products, err := Products()
	if err != nil {
		t.Fatal(err)
	}
	adapters := testAdapters(t)
	var d Discovery
	for _, p := range products {
		if p.ID == "opencode" {
			d.Product = p
		}
	}
	for _, a := range adapters {
		if a.ID() == "opencode" {
			d.Adapter = a
		}
	}
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	for _, key := range []string{"OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG_CONTENT"} {
		t.Setenv(key, "")
	}
	d.Version = "1.7.0"
	adapter, ok := d.stdioLocation()
	if !ok {
		t.Fatal("supported file scope rejected")
	}
	r, err := adapter.InstallStdio("channelterm")
	if err != nil || r.Path != filepath.Join(root, "opencode", "opencode.json") {
		t.Fatal(r, err)
	}
	saved, err := readJSON(r.Path)
	if err != nil {
		t.Fatal(err)
	}
	section := saved["mcp"].(map[string]any)
	if section["channelterm"] == nil || section["servers"] != nil {
		t.Fatal("wrong 1.x config section")
	}
	d.Version = "3.0.0"
	if _, ok := d.stdioLocation(); ok {
		t.Fatal("unknown version admitted")
	}
	d.Version = "2.0.0"
	t.Setenv("OPENCODE_CONFIG", "custom.json")
	if _, ok := d.stdioLocation(); ok {
		t.Fatal("ambiguous config override admitted")
	}
	t.Setenv("OPENCODE_CONFIG", "")
	if err := os.WriteFile(r.Path+"c", []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.stdioLocation(); ok {
		t.Fatal("shadowed config admitted")
	}
}

func TestRegistryChecksOnlySelectedRegistrationAndRedactsResults(t *testing.T) {
	products, err := Products()
	if err != nil {
		t.Fatal(err)
	}
	cfg := ConfigurationFor("http://127.0.0.1:37099/mcp", "CL-"+strings.Repeat("a", 32))
	for _, p := range products {
		if p.Status.Config == nil {
			continue
		}
		t.Run(p.ID, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv(p.Status.Config.DirectoryEnv, dir)
			path := filepath.Join(dir, p.Status.Config.File)
			check := func(want string) RegistrationStatus {
				t.Helper()
				state, err := p.Registration(t.Context(), "", cfg)
				if state.State != want {
					t.Fatalf("state=%s want=%s err=%v", state.State, want, err)
				}
				raw, err := json.Marshal(state)
				if err != nil || strings.Contains(string(raw), "test-only-secret") {
					t.Fatal("configuration value leaked")
				}
				return state
			}
			check("available")
			root := map[string]any{"other": map[string]any{"command": "private-path"}}
			write := func() {
				t.Helper()
				data, _ := json.Marshal(map[string]any{p.Status.Config.Key: root})
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			write()
			check("available")
			root[serverName] = map[string]any{"url": "test-only-secret"}
			write()
			legacy, err := p.InspectLegacy(t.Context(), "")
			if err != nil || legacy.State != "conflict" || legacy.Fingerprint != "" || len(legacy.Differences) != 0 {
				t.Fatal("passive legacy check returned actionable or incomplete information", err)
			}
			check("available")
			entry := map[string]any{"url": cfg.URL, "headers": map[string]any{"Authorization": "Bearer ${" + cfg.Variable + "}"}}
			if p.ID == "claude-code" {
				entry["type"] = "http"
			}
			root[cfg.Name] = entry
			write()
			check("registered")
			entry["headers"] = map[string]any{"Authorization": "Bearer test-only-secret"}
			write()
			conflict := check("conflict")
			if len(conflict.Fingerprint) != 64 || len(conflict.Differences) == 0 {
				t.Fatal("missing conflict evidence")
			}
			entry["url"] = "http://127.0.0.1:1/test-only-secret?q=test-only-secret"
			write()
			changed := check("conflict")
			if changed.Fingerprint == conflict.Fingerprint {
				t.Fatal("stale fingerprint")
			}
			if err := p.ChangeRegistration(t.Context(), "", cfg, "replace-cli", conflict.Fingerprint); err == nil {
				t.Fatal("stale replacement accepted")
			}
			if err := p.ChangeRegistration(t.Context(), "", cfg, "remove-cli", ""); err == nil {
				t.Fatal("conflicting entry removed")
			}
			entry["url"] = false
			write()
			check("unknown")
			root[cfg.Name] = nil
			write()
			check("unknown")
			if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			check("unknown")
			t.Setenv(p.Status.Config.DirectoryEnv, "relative")
			check("unknown")
		})
	}
}

func TestRegistryTemplatesUseIdentityAndProductShape(t *testing.T) {
	products, err := Products()
	if err != nil {
		t.Fatal(err)
	}
	cfg := ConfigurationFor("http://127.0.0.1:37099/mcp", "CL-"+strings.Repeat("b", 32))
	for _, p := range products {
		for _, version := range []string{"1.9.0", "2.0.0"} {
			example, err := p.Template(cfg, version)
			if err != nil || !strings.Contains(example, cfg.Name) || !strings.Contains(example, cfg.Variable) || !strings.Contains(example, cfg.URL) {
				t.Fatal(p.ID, version, err)
			}
			if p.ID == "opencode" {
				var root map[string]any
				if err := json.Unmarshal([]byte(example), &root); err != nil {
					t.Fatal(err)
				}
				section := root["mcp"].(map[string]any)
				if version == "2.0.0" {
					section = section["servers"].(map[string]any)
				}
				if section[cfg.Name] == nil {
					t.Fatal("wrong OpenCode version")
				}
			}
		}
	}
}

func TestRegistryResolvesNativeAndPackageLaunchers(t *testing.T) {
	p := Product{ID: "example", Executable: "example"}
	root := t.TempDir()
	modules := filepath.Join(root, "node_modules")
	bin := filepath.Join(modules, ".bin")
	pkg := filepath.Join(modules, "example")
	for _, dir := range []string{bin, pkg} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	js := filepath.Join(pkg, "cli.js")
	if err := os.WriteFile(js, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		entry := filepath.Join(bin, "example")
		if err := os.Symlink(js, entry); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin)
		path, err := p.ResolveCLI("")
		if err != nil || path != entry {
			t.Fatal(path, err)
		}
		return
	}
	node := filepath.Join(bin, "node.exe")
	if err := os.WriteFile(node, nil, 0700); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(bin, "example.cmd")
	global := filepath.Join(root, "example.cmd")
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(local, `"%dp0%\..\example\cli.js" %*`)
	write(global, `"%dp0%\node_modules\example\example.exe" %*`)
	native := filepath.Join(pkg, "example.exe")
	write(native, "")
	l, err := p.Launcher(local)
	if err != nil || l.File != node || len(l.Prefix) != 1 || l.Prefix[0] != js {
		t.Fatal(l, err)
	}
	l, err = p.Launcher(global)
	if err != nil || l.File != native || len(l.Prefix) != 0 {
		t.Fatal(l, err)
	}
	write(global, `"%dp0%\..\example\cli.js" %*`)
	if _, err := p.Launcher(global); err == nil {
		t.Fatal("invalid launcher accepted")
	}
}
