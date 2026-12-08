package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// Channel Valve denials belong to the Host configuration domain. Keep them
// alongside its protected authority, outside restorable catalogs and TOML.
func (s ClientStore) channelValvePath() (string, error) {
	if s.Path == "" {
		return "", errors.New("Channel Valve persistence requires a Host identity domain")
	}
	// First-run callers may supply a registry whose parent does not yet
	// exist. Resolve the same real directory even if protected sibling
	// denials survived removal of the ordinary registration directory.
	if err := os.MkdirAll(filepath.Dir(s.Path), 0700); err != nil {
		return "", err
	}
	dir, err := s.SSHAuthorityDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "channel-valves.json"), nil
}

type channelValveFile struct {
	Version int                         `json:"version"`
	Closed  map[string]ManualConnection `json:"closed"`
}

const maxValveBytes = 4 << 20

// ClosedChannelValves loads explicit denials by immutable Channel ID. Keep
// the original endpoint so an unbound alias still has a veto after a restart.
func (s ClientStore) ClosedChannelValves() (map[string]ManualConnection, error) {
	path, err := s.channelValvePath()
	if err != nil {
		return nil, err
	}
	data, err := readBoundedAuthFile(path, maxValveBytes)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string]ManualConnection), nil
	}
	if err != nil {
		return nil, err
	}
	var file channelValveFile
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&file) != nil || d.Decode(new(any)) != io.EOF || file.Version != 1 || file.Closed == nil {
		return nil, errors.New("invalid Host Channel Valve file")
	}
	for id, endpoint := range file.Closed {
		if !validValveRecord(id, endpoint) {
			return nil, errors.New("invalid Host Channel Valve record")
		}
	}
	return file.Closed, nil
}

func validValveRecord(id string, key ManualConnection) bool {
	return ValidChannelID(id) && (key.Transport == "serial" || key.Transport == "ssh") &&
		key.Endpoint != "" && !strings.ContainsFunc(key.Endpoint, unicode.IsControl)
}

// SetChannelValveClosed atomically updates one denial in this Host domain.
// Unrelated ID records are preserved across concurrent writers.
func (s ClientStore) SetChannelValveClosed(ctx context.Context, id string, key ManualConnection, closed bool) error {
	if !validValveRecord(id, key) {
		return errors.New("invalid Channel Valve target")
	}
	path, err := s.channelValvePath()
	if err != nil {
		return err
	}
	return withConfigLock(ctx, path, 0700, func() error {
		records, err := s.ClosedChannelValves()
		if err != nil {
			return err
		}
		if closed {
			records[id] = key
		} else {
			delete(records, id)
		}
		data, err := json.Marshal(channelValveFile{Version: 1, Closed: records})
		if err != nil {
			return err
		}
		if len(data) > maxValveBytes {
			return errors.New("Host Channel Valve file exceeds size limit")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return writeFileAtomically(path, data, 0600)
	})
}
