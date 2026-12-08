package config

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecutorCanBeClaimedAfterProcessExit(t *testing.T) {
	const domainEnv = "CHANNELTERM_TEST_EXECUTOR_DOMAIN"
	const catalogEnv = "CHANNELTERM_TEST_EXECUTOR_CATALOG"
	domain, catalogDir := os.Getenv(domainEnv), os.Getenv(catalogEnv)
	child := domain != ""
	if !child {
		domain, catalogDir = t.TempDir(), t.TempDir()
	}
	store, err := loadHTTPHost(filepath.Join(domain, "http-host.json"))
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(store.Path), "http-clients-"), ".json")
	catalog := ChannelCatalog{Path: filepath.Join(catalogDir, "channels.json")}
	if child {
		if _, err := store.ClaimExecutor(id, catalog, store.Path); err != nil {
			t.Fatal(err)
		}
		os.Exit(23) // Leave the process without running Host cleanup.
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestExecutorCanBeClaimedAfterProcessExit$")
	cmd.Env = append(os.Environ(), domainEnv+"="+domain, catalogEnv+"="+catalogDir)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatalf("unexpected child exit: %v, %s", err, out)
	}
	release, err := store.ClaimExecutor(id, catalog, store.Path)
	if err != nil {
		t.Fatal("failed to acquire after process exit", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}

func TestExecutorReservesOnlyTheDesignatedPrivateHost(t *testing.T) {
	dir := t.TempDir()
	store, err := loadHTTPHost(filepath.Join(dir, "http-host.json"))
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(store.Path), "http-clients-"), ".json")
	catalog := ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	if _, err := store.ClaimExecutor("another-host", catalog, store.Path); err == nil {
		t.Fatal("wrong identity acquired the executor")
	}
	child := filepath.Join(dir, "shared")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	for _, overlap := range []string{dir, child, filepath.Dir(dir)} {
		if release, err := store.ClaimExecutor(id, ChannelCatalog{Path: filepath.Join(overlap, "channels.json")}, store.Path); err == nil {
			_ = release()
			t.Fatal("overlapping authentication and catalog directories", overlap)
		}
	}
	authority, err := store.SSHAuthorityDirectory()
	if err != nil {
		t.Fatal(err)
	}
	for _, settingsDir := range []string{authority, filepath.Dir(authority)} {
		if release, err := store.ClaimExecutor(id, catalog, filepath.Join(settingsDir, "config.toml")); err == nil {
			_ = release()
			t.Fatal("accepted restorable settings directory overlapping live SSH authority", settingsDir)
		}
	}
	release, err := store.ClaimExecutor(id, catalog, store.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if duplicate, err := store.ClaimExecutor(id, catalog, store.Path); !errors.Is(err, ErrChannelOwned) {
		if duplicate != nil {
			_ = duplicate()
		}
		t.Fatal("overlapping executor lifetimes", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	successor, err := store.ClaimExecutor(id, catalog, store.Path)
	if err != nil {
		t.Fatal("successor rejected", err)
	}
	defer successor()
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if duplicate, err := store.ClaimExecutor(id, catalog, store.Path); !errors.Is(err, ErrChannelOwned) {
		if duplicate != nil {
			_ = duplicate()
		}
		t.Fatal("late cleanup released successor", err)
	}
}
