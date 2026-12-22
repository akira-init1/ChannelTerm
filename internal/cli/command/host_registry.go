package command

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// A record is a discovery hint, never proof that the process still owns the listener.
type hostRecord struct {
	Instance string `json:"instance"`
	Address  string `json:"address"`
	Path     string `json:"path"`
	PID      int    `json:"pid"`
}

func (r hostRecord) endpoint() string { return httpEndpoint(r.Address, r.Path) }

func hostDirectory() (string, error) {
	path, err := config.DefaultPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "runtime", "hosts"), nil
}

func (r hostRecord) valid() bool {
	id, err := hex.DecodeString(r.Instance)
	if err != nil || len(id) != 16 || r.PID <= 0 {
		return false
	}
	u, err := localSSHHostEndpoint(r.endpoint())
	return err == nil && u.Host == r.Address && u.EscapedPath() == r.Path
}

// publishHost is called once the loopback listener is bound and both handlers
// are installed. Each incarnation owns a distinct file, including after restart.
func publishHost(r hostRecord) (func(), error) {
	dir, err := hostDirectory()
	if err != nil {
		return nil, err
	}
	if !r.valid() {
		return nil, errors.New("invalid local Host address or MCP path")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".host-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(r)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, r.Instance+".json")
	if err = os.Rename(tmp.Name(), path); err != nil {
		return nil, err
	}
	return func() { removeHostRecord(path, r) }, nil
}

func newHostRecord(address, path string) hostRecord {
	var id [16]byte
	rand.Read(id[:])
	return hostRecord{Instance: hex.EncodeToString(id[:]), Address: address, Path: path, PID: os.Getpid()}
}

func readHostRecord(path string) (hostRecord, error) {
	var record hostRecord
	info, err := os.Lstat(path)
	if err != nil {
		return record, err
	}
	if !info.Mode().IsRegular() || info.Size() > 16384 {
		return record, errors.New("invalid Host record file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return record, err
	}
	if json.Unmarshal(data, &record) != nil || !record.valid() || filepath.Base(path) != record.Instance+".json" {
		return hostRecord{}, errors.New("invalid Host record")
	}
	return record, nil
}

func removeHostRecord(path string, expected hostRecord) {
	if current, err := readHostRecord(path); err == nil && current == expected {
		_ = os.Remove(path)
	}
}

func hostConnectionRefused(err error) bool { return errors.Is(err, hostRefusedError) }

// inspectHost never starts a process or uses the legacy destructive stop verb.
// The TLS operator channel authenticates both peers before exchanging a bearer.
func inspectHost(ctx context.Context, endpoint string) (hostView, error) {
	u, err := localSSHHostEndpoint(endpoint)
	if err != nil {
		return hostView{}, errors.New("management requires a loopback HTTP endpoint with port and path")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	reply, err := localHostRequest(ctx, u.Host, sshSetupMessage{Kind: "host-info", MCPPath: u.EscapedPath()})
	if err != nil {
		if ctx.Err() != nil {
			return hostView{}, ctx.Err()
		}
		if !hostConnectionRefused(err) {
			if _, probeErr := localHostRequest(ctx, u.Host, sshSetupMessage{Kind: "probe"}); probeErr == nil {
				return hostView{}, errors.New("wrong MCP path or older Host without instance verification; check the URL or exit from its original window")
			}
		}
		return hostView{}, err
	}
	if reply.View == nil || !reply.View.Record.valid() || reply.View.Record.Address != u.Host || !sameMCPPath(reply.View.Record.Path, u.EscapedPath()) {
		return hostView{}, errors.New("unverified Host identity or path")
	}
	return *reply.View, nil
}

// discoverHosts checks only published addresses and the conventional default.
// A timeout or an authentication failure is not evidence of a dead process.
func discoverHosts(ctx context.Context) ([]hostView, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	dir, err := hostDirectory()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var hosts []hostView
	var problems []error
	defaultEndpoint := configuredHostEndpoint()
	defaultSeen := false
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if ctx.Err() != nil {
			return hosts, ctx.Err()
		}
		path := filepath.Join(dir, entry.Name())
		r, err := readHostRecord(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if r.endpoint() == defaultEndpoint {
			defaultSeen = true
		}
		view, err := inspectHost(ctx, r.endpoint())
		if err != nil {
			if hostConnectionRefused(err) {
				removeHostRecord(path, r)
				continue
			}
			problems = append(problems, fmt.Errorf("%s: %w", r.endpoint(), err))
			continue
		}
		if view.Record != r {
			if view.Record.Instance != r.Instance {
				removeHostRecord(path, r)
			}
			problems = append(problems, fmt.Errorf("%s: Host instance changed, retry", r.endpoint()))
			continue
		}
		hosts = append(hosts, view)
	}
	if !defaultSeen {
		view, err := inspectHost(ctx, defaultEndpoint)
		if err == nil {
			hosts = append(hosts, view)
		} else if !hostConnectionRefused(err) {
			problems = append(problems, fmt.Errorf("%s: %w", defaultEndpoint, err))
		}
	}
	slices.SortFunc(hosts, func(a, b hostView) int { return strings.Compare(a.Record.endpoint(), b.Record.endpoint()) })
	return hosts, errors.Join(problems...)
}
