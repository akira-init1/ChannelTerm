package config

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHTTPHostIdentityConcurrentCreationAndTokenIndependence(t *testing.T) {
	directory := t.TempDir()
	t.Setenv(HostConfigDirectoryEnv, directory)
	t.Setenv("CHANNELTERM_HTTP_AUTH_TOKEN", "not-a-host-identity")
	const callers = 12
	type result struct {
		store ClientStore
		err   error
	}
	results := make(chan result, callers)
	for range callers {
		go func() { s, err := DefaultClientStore(); results <- result{s, err} }()
	}
	var path string
	for range callers {
		got := <-results
		if got.err != nil {
			t.Fatal(got.err)
		}
		if path == "" {
			path = got.store.Path
		}
		if got.store.Path != path {
			t.Fatal("concurrent Host identity diverged")
		}
	}
	if _, err := os.Stat(filepath.Join(directory, "http-auth-token")); !os.IsNotExist(err) {
		t.Fatal("created retired shared token")
	}
	t.Setenv("CHANNELTERM_HTTP_AUTH_TOKEN", "another-client-token")
	store, err := DefaultClientStore()
	if err != nil || store.Path != path {
		t.Fatal("client token changed Host identity")
	}
	token, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	again, err := store.LoadOrCreateLocalClientToken()
	if err != nil || again != token {
		t.Fatal("management credential not stable")
	}
	if runtime.GOOS != "windows" {
		for _, file := range []string{path, store.LocalClientTokenPath(), filepath.Join(directory, "http-host.json")} {
			info, err := os.Stat(file)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatal("private authentication file permissions")
			}
		}
	}
	t.Setenv(HostConfigDirectoryEnv, t.TempDir())
	other, err := DefaultClientStore()
	if err != nil || other.Path == path {
		t.Fatal("independent Host directories not isolated")
	}
	if _, ok, err := other.Authenticate(token); err != nil || ok {
		t.Fatal("another Host accepted credential")
	}
}

func legacyStoreFixture(t *testing.T, directory, token string) ClientStore {
	t.Helper()
	digest := sha256.Sum256([]byte(token))
	return ClientStore{Path: filepath.Join(directory, "http-clients-"+hex.EncodeToString(digest[:])+".json")}
}

func TestNewHTTPHostIgnoresLegacyRegistrations(t *testing.T) {
	directory := t.TempDir()
	t.Setenv(HostConfigDirectoryEnv, directory)
	legacy := legacyStoreFixture(t, directory, "old")
	_, token, err := legacy.Register("old agent", "agent")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "http-auth-token"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"old", token} {
		if _, ok, err := store.Authenticate(key); err != nil || ok {
			t.Fatal("legacy credential imported", err)
		}
	}
}

func TestHTTPHostIdentityRejectsCorruptionWithoutLegacyFallback(t *testing.T) {
	for _, raw := range []string{`{}`, `{"version":1,"host_id":"../escape"}`, `{"version":2,"host_id":"H-0123456789abcdef0123456789abcdef"}`, strings.Repeat("x", 4097)} {
		directory := t.TempDir()
		t.Setenv(HostConfigDirectoryEnv, directory)
		if err := os.WriteFile(filepath.Join(directory, "http-host.json"), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := DefaultClientStore(); err == nil {
			t.Fatal("corrupt identity replaced")
		}
	}
	directory := t.TempDir()
	t.Setenv(HostConfigDirectoryEnv, directory)
	store, err := DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(store.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := DefaultClientStore(); err == nil {
		t.Fatal("missing registry silently recreated")
	}
	t.Setenv(HostConfigDirectoryEnv, "relative")
	if _, err := DefaultClientStore(); err == nil {
		t.Fatal("relative Host directory accepted")
	}
}
