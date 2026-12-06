package mcp

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/pelletier/go-toml/v2"
)

// installStdioFile preserves an occupied name and verifies the exact configured
// command after writing. JSON normalization equates decoded and typed argv slices.
func installStdioFile(path, command string, isTOML bool, encode func(Endpoint) (map[string]any, error), collection func(map[string]any) (map[string]any, error)) (InstallResult, error) {
	result := InstallResult{Path: path}
	endpoint := DefaultEndpoint()
	endpoint.Command = command
	entry, err := encode(endpoint)
	if err != nil {
		return result, err
	}
	want, err := json.Marshal(entry)
	if err != nil {
		return result, err
	}
	read := func() (root, servers map[string]any, fingerprint string, err error) {
		data, exists, err := readRepairFile(path)
		if err != nil {
			return nil, nil, "", err
		}
		root, err = decodeClientConfig(data, exists, isTOML)
		if err != nil {
			return nil, nil, "", err
		}
		servers, err = collection(root)
		return root, servers, repairFingerprint(data, exists), err
	}
	root, servers, before, err := read()
	if err != nil {
		return result, err
	}
	matches := func(v any) bool {
		data, err := json.Marshal(v)
		return err == nil && bytes.Equal(data, want)
	}
	if existing, ok := servers[serverName]; ok {
		if !matches(existing) {
			return result, errors.New("existing ChannelTerm entry conflicts with the stdio configuration")
		}
		result.AlreadyPresent = true
		return result, nil
	}
	servers[serverName] = entry
	var data []byte
	if isTOML {
		data, err = toml.Marshal(root)
	} else {
		data, err = json.MarshalIndent(root, "", "  ")
		data = append(data, '\n')
	}
	if err != nil {
		return result, err
	}
	current, err := RepairFingerprint(path)
	if err != nil {
		return result, err
	}
	if current != before {
		return result, errors.New("client configuration changed during setup")
	}
	if err := writeConfigAtomic(path, data, true); err != nil {
		return result, err
	}
	_, servers, _, err = read()
	if err != nil {
		return result, err
	}
	if !matches(servers[serverName]) {
		return result, errors.New("could not verify saved stdio configuration")
	}
	return result, nil
}
