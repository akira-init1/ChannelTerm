package mcp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortableAndExternalDefinitions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "registry")
	find := func(id string) RegistryEntry {
		t.Helper()
		entries, err := LoadRegistry(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.ID == id {
				return e
			}
		}
		t.Fatalf("missing %s", id)
		return RegistryEntry{}
	}
	if e := find("pi"); e.Source != "Built-in" || e.Problem != nil {
		t.Fatal(e)
	}
	path, err := ExportDefinition(dir, "pi", false)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edit := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	edit(bytes.Replace(original, []byte("\"Pi\""), []byte("\"My Pi\""), 1))
	selected := find("pi")
	if selected.Product.Name != "My Pi" || selected.Source != "External" || selected.Problem != nil {
		t.Fatal(selected)
	}
	if err := os.WriteFile(filepath.Join(dir, "schema.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct {
		name string
		data []byte
	}{
		{"syntax", []byte("{")}, {"duplicate", bytes.Replace(original, []byte("\"id\":"), []byte("\"id\":\"pi\",\"id\":"), 1)},
		{"version", bytes.Replace(original, []byte("\"id\":"), []byte("\"schemaVersion\":2,\"id\":"), 1)},
		{"schema", bytes.Replace(original, []byte("\"logo.svg\""), []byte("true"), 1)},
		{"ID", bytes.Replace(original, []byte("\"id\": \"pi\""), []byte("\"id\":\"other\""), 1)},
		{"path", bytes.Replace(original, []byte("\"mcp.json\""), []byte("\"..\""), 1)},
		{"capability", bytes.Replace(original, []byte("\"--help\""), []byte("\"--execute\""), 1)},
		{"placeholder", bytes.Replace(original, []byte("{{name}}"), []byte("{{bad}}"), 1)},
		{"auth", bytes.Replace(original, []byte("\"bearer-env\""), []byte("\"bearer-header\""), 1)},
		{"probe", bytes.Replace(original, []byte("\"rows\": \"servers\","), nil, 1)},
	} {
		t.Run(bad.name, func(t *testing.T) {
			edit(bad.data)
			e := find("pi")
			if e.Problem == nil || e.Product.ID != "" || e.Source != "External" {
				t.Fatal(e)
			}
			if e := find("codex"); e.Problem != nil || e.Product.ID != "codex" {
				t.Fatal(e)
			}
		})
	}
	if selected.Product.CheckDefinition() == nil {
		t.Fatal("stale selection accepted")
	}
	if _, err := ExportDefinition(dir, "pi", false); err == nil {
		t.Fatal("export clobbered existing file")
	}
	previous, _ := os.ReadFile(path)
	if _, err = ExportDefinition(dir, "pi", true); err != nil {
		t.Fatal(err)
	}
	backups, _ := filepath.Glob(path + ".backup-*")
	if len(backups) != 1 {
		t.Fatal(backups)
	}
	backup, err := os.ReadFile(backups[0])
	if err != nil || !bytes.Equal(backup, previous) {
		t.Fatal("backup lost")
	}
	if e := find("pi"); e.Problem != nil || e.Product.Name != "Pi" {
		t.Fatal(e)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// A removed external definition restores its builtin even if a reset backup
	// keeps the directory alive.
	if e := find("pi"); e.Source != "Built-in" || e.Problem != nil {
		t.Fatal(e)
	}
}

func TestSyncRegistryOwnershipAndDrafts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "registry")
	syncAndCheck := func(want ...string) {
		t.Helper()
		rows, err := SyncRegistry(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range want {
			if !strings.Contains(strings.Join(rows, "\n"), s) {
				t.Fatal(s, rows)
			}
		}
	}
	syncAndCheck("codex/agent.json: initialized", "schema.json: initialized")
	syncAndCheck("pi/agent.json: unchanged")
	err := filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if filepath.Ext(path) == ".svg" {
			t.Fatal(path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	custom, err := AddDefinition(dir, "mine", "My Agent", "MyCLI")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"mine", "pi", "../mine", "nul", "Bad"} {
		if _, err := AddDefinition(dir, id, "X", "test"); err == nil {
			t.Fatal(id)
		}
	}
	data, err := os.ReadFile(custom)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = decodeDefinition("mine", data); err == nil || !strings.Contains(err.Error(), "draft") {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte("\"draft\": true"), []byte("\"draft\": false"), 1)
	if err = os.WriteFile(custom, data, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := decodeDefinition("mine", data)
	if err != nil || p.Executable != "MyCLI" || p.Name != "My Agent" {
		t.Fatal(p, err)
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	write := func(path string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, path), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var baseline registryBaseline
	if err := json.Unmarshal(read(baselinePath), &baseline); err != nil {
		t.Fatal(err)
	}
	old := []byte("previous official definition")
	write("pi/agent.json", old)
	baseline.Files["pi/agent.json"] = digestResource(old)
	baseline.Files["mine/agent.json"] = digestResource(data)
	delete(baseline.Files, "opencode/agent.json")
	b, _ := json.Marshal(baseline)
	write(baselinePath, b)
	write("codex/agent.json", []byte("my edit"))
	syncAndCheck("pi/agent.json: updated", "codex/agent.json: modified by user", "opencode/agent.json: no baseline", "no longer bundled", "disabled")
	if bytes.Equal(read("pi/agent.json"), old) || string(read("codex/agent.json")) != "my edit" || !bytes.Equal(read("mine/agent.json"), data) {
		t.Fatal("wrong ownership decision")
	}
	write(baselinePath, []byte("{"))
	syncAndCheck("Baseline unreadable", "no baseline")
	if string(read(baselinePath)) != "{" {
		t.Fatal("overwrote damaged baseline")
	}
}

func TestRegistryRefusesRedirectedDirectory(t *testing.T) {
	parent := t.TempDir()
	outside := t.TempDir()
	dir := filepath.Join(parent, "registry")
	if err := os.Symlink(outside, dir); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := SyncRegistry(dir); err == nil {
		t.Fatal("registry redirected")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestRegistryPreservesConcurrentSaveAndInterruptedDefinition(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "registry")
	path, err := ExportDefinition(dir, "codex", false)
	if err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := bytes.Replace(old, []byte("\"Codex\""), []byte("\"My Editor Save\""), 1)
	if err = os.WriteFile(path, edited, 0600); err != nil {
		t.Fatal(err)
	}
	w, err := registryForWrite(dir)
	if err != nil {
		t.Fatal(err)
	}
	relative := filepath.Join("codex", "agent.json")
	err = w.replaceDefinition(relative, old, []byte("new release"))
	w.close()
	if err == nil {
		t.Fatal("stale read overwrote editor")
	}
	result, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(result, edited) {
		t.Fatal("editor bytes lost", err)
	}
	if err = os.Mkdir(path+".update", 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(path, filepath.Join(path+".update", "previous")); err != nil {
		t.Fatal(err)
	}
	entries, err := LoadRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.ID == "codex" && (e.Problem == nil || e.Product.ID != "") {
			t.Fatal("interrupted override fell back", e)
		}
	}
	if _, err = SyncRegistry(dir); err == nil {
		t.Fatal("overwrote interrupted update")
	}
	result, err = os.ReadFile(filepath.Join(path+".update", "previous"))
	if err != nil || !bytes.Equal(result, edited) {
		t.Fatal("recovery bytes lost", err)
	}
}
