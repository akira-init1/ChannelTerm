package mcp

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

type codexAdapter struct {
	options options
	path    string
}

// newCodexAdapter selects Codex's user-level TOML location. Direct editing is
// used here so init can preserve unrelated configuration in one atomic update.
func newCodexAdapter(options options) *codexAdapter {
	return &codexAdapter{options: options, path: filepath.Join(options.home, ".codex", "config.toml")}
}

func (*codexAdapter) ID() string { return "codex" }

func (*codexAdapter) Name() string { return "Codex" }

func (a *codexAdapter) Detect() (bool, error) {
	exists, err := fileExists(a.path)
	return exists || executableExists(a.options.lookPath, "codex"), err
}

func (a *codexAdapter) HasChannelTerm() (bool, error) {
	root, err := readTOML(a.path)
	if err != nil {
		return false, err
	}
	servers, err := tomlObject(root, "mcp_servers")
	if err != nil {
		return false, err
	}
	return hasRegistration(servers), nil
}

func (*codexAdapter) Example(endpoint Endpoint) (string, error) {
	entry, err := codexEntry(endpoint)
	if err != nil {
		return "", err
	}
	data, err := writeTOMLExample(map[string]any{"mcp_servers": map[string]any{endpoint.key(): entry}})
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (a *codexAdapter) Install(endpoint Endpoint) (InstallResult, error) {
	root, err := readTOML(a.path)
	if err != nil {
		return InstallResult{Path: a.path}, err
	}
	servers, err := tomlObject(root, "mcp_servers")
	if err != nil {
		return InstallResult{Path: a.path}, err
	}
	// A pre-existing entry may carry a deliberate command or transport choice.
	// Leave it intact so a repeat install is safe and idempotent.
	if previous, exists := servers[endpoint.key()]; exists {
		return existingRegistration(a.path, previous, endpoint)
	}
	entry, err := codexEntry(endpoint)
	if err != nil {
		return InstallResult{Path: a.path}, err
	}
	// Append only the new table so user comments and formatting survive.
	original, err := os.ReadFile(a.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return InstallResult{Path: a.path}, err
	}
	body, err := toml.Marshal(map[string]any{"mcp_servers": map[string]any{endpoint.key(): entry}})
	if err != nil {
		return InstallResult{Path: a.path}, err
	}
	body = bytes.TrimPrefix(body, []byte("[mcp_servers]\n"))
	updated := append(append(original, '\n'), body...)
	var check map[string]any
	if err := toml.Unmarshal(updated, &check); err != nil {
		return InstallResult{Path: a.path}, fmt.Errorf("cannot append Codex registration safely: %w", err)
	}
	if err := atomicWrite(a.path, updated); err != nil {
		return InstallResult{Path: a.path}, err
	}
	return InstallResult{Path: a.path}, nil
}

// codexEntry is the sole conversion from the shared Endpoint to Codex's TOML
// MCP-server fields; both Example and Install call it to prevent drift.
func codexEntry(endpoint Endpoint) (map[string]any, error) {
	if err := endpoint.Validate(); err != nil {
		return nil, err
	}
	switch endpoint.Transport {
	case TransportStdio:
		return map[string]any{"command": endpoint.Command, "args": endpoint.Args}, nil
	case TransportStreamableHTTP:
		entry := map[string]any{"url": endpoint.URL}
		if headers := cloneHeaders(endpoint.Headers); headers != nil {
			entry["http_headers"] = headers
		}
		return entry, nil
	default:
		return nil, fmt.Errorf("unsupported Codex transport %q", endpoint.Transport)
	}
}

// writeTOMLExample uses the production TOML encoder so displayed syntax cannot
// diverge from the syntax an install writes.
func writeTOMLExample(root map[string]any) ([]byte, error) {
	data, err := toml.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("encode Codex example: %w", err)
	}
	return data, nil
}
