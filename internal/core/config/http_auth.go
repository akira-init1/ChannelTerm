package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofrs/flock"
)

// HostConfigDirectoryEnv selects an independent local HTTP authentication domain.
// It is an absolute directory, not a credential or a remote endpoint selector.
const HostConfigDirectoryEnv = "CHANNELTERM_HOST_CONFIG_DIR"

// hostIdentity is published last during initialization. Its public ID
// selects credential storage; knowledge of the ID never authorizes a request.
type hostIdentity struct {
	Version int    `json:"version"`
	ID      string `json:"host_id"`
}

// DefaultHTTPAuthTokenPath identifies the retired default token for installer
// cleanup only. Runtime authentication never loads or creates this credential.
func DefaultHTTPAuthTokenPath() (string, error) {
	path, err := DefaultPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "http-auth-token"), nil
}

// DefaultHTTPHostPath returns the public Host identity manifest path. Explicit
// directories isolate independent Hosts without coupling identity to any token.
func DefaultHTTPHostPath() (string, error) {
	if directory := os.Getenv(HostConfigDirectoryEnv); directory != "" {
		if !filepath.IsAbs(directory) {
			return "", fmt.Errorf("%s must be an absolute directory", HostConfigDirectoryEnv)
		}
		return filepath.Join(directory, "http-host.json"), nil
	}
	configPath, err := DefaultPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(configPath), "http-host.json"), nil
}

// DefaultClientStore resolves the stable Host identity and its registration store. Client environment tokens are ignored.
func DefaultClientStore() (ClientStore, error) {
	path, err := DefaultHTTPHostPath()
	if err != nil {
		return ClientStore{}, err
	}
	return loadHTTPHost(path)
}

// ReadLocalManagementToken loads the existing local management credential
// without bootstrapping a Host domain or registering a client. The Host still
// authenticates the credential against its current registration store.
func ReadLocalManagementToken() (string, error) {
	path, err := DefaultHTTPHostPath()
	if err != nil {
		return "", err
	}
	data, err := readBoundedAuthFile(path, 4096)
	if err != nil {
		return "", fmt.Errorf("read local Host identity: %w", err)
	}
	identity, err := parseHostIdentity(data)
	if err != nil {
		return "", err
	}
	store := ClientStore{Path: filepath.Join(filepath.Dir(path), "http-clients-"+identity.ID+".json")}
	data, err = readBoundedAuthFile(store.LocalClientTokenPath(), 4096)
	if err != nil {
		return "", fmt.Errorf("read local management credential: %w", err)
	}
	token := strings.TrimSpace(string(data))
	if !IsManagementToken(token) || strings.ContainsAny(token, "\r\n \t") {
		return "", errors.New("invalid local management credential")
	}
	return token, nil
}

func readBoundedAuthFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("authentication file exceeds size limit")
	}
	return data, nil
}

func parseHostIdentity(data []byte) (hostIdentity, error) {
	var identity hostIdentity
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&identity) != nil || decoder.Decode(new(any)) != io.EOF || identity.Version != 1 {
		return hostIdentity{}, errors.New("invalid HTTP Host identity")
	}
	id, err := hex.DecodeString(strings.TrimPrefix(identity.ID, "H-"))
	if err != nil || len(id) != 16 || identity.ID != "H-"+hex.EncodeToString(id) {
		return hostIdentity{}, errors.New("invalid HTTP Host identity")
	}
	return identity, nil
}

// loadHTTPHost serializes publishers. New files are prepared before publishing
// the manifest, so a failed initialization cannot expose partial authority. Existing
// manifests never consult legacy files; corruption/missing stores fail closed.
func loadHTTPHost(path string) (ClientStore, error) {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return ClientStore{}, err
	}
	lock := flock.New(path + ".lock")
	if err := lock.Lock(); err != nil {
		return ClientStore{}, err
	}
	defer lock.Unlock()
	data, err := readBoundedAuthFile(path, 4096)
	if err == nil {
		identity, err := parseHostIdentity(data)
		if err != nil {
			return ClientStore{}, err
		}
		store := ClientStore{Path: filepath.Join(directory, "http-clients-"+identity.ID+".json")}
		if _, err := os.Stat(store.Path); err != nil {
			return ClientStore{}, fmt.Errorf("Host client store unavailable: %w", err)
		}
		if _, err := store.read(); err != nil {
			return ClientStore{}, err
		}
		return store, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return ClientStore{}, err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return ClientStore{}, err
	}
	identity := hostIdentity{Version: 1, ID: "H-" + hex.EncodeToString(random[:])}
	store := ClientStore{Path: filepath.Join(directory, "http-clients-"+identity.ID+".json")}
	data, err = json.MarshalIndent(clientFile{Version: 1}, "", "  ")
	if err != nil {
		return ClientStore{}, err
	}
	if err := writeFileAtomically(store.Path, append(data, '\n'), 0o600); err != nil {
		return ClientStore{}, err
	}
	data, err = json.Marshal(identity)
	if err != nil {
		return ClientStore{}, err
	}
	if err := writeFileAtomically(path, append(data, '\n'), 0o600); err != nil {
		return ClientStore{}, err
	}
	return store, nil
}
