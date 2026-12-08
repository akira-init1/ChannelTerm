package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// ClaimExecutor selects an existing local HTTP identity for one running
// service. Catalog backups must exclude its private authentication directory.
// The returned release belongs to the service through shutdown. The kernel
// also releases the identity when the process exits without cleanup.
func (s ClientStore) ClaimExecutor(id string, catalog ChannelCatalog, settingsPath string) (func() error, error) {
	authDir := filepath.Dir(s.Path)
	data, err := readBoundedAuthFile(filepath.Join(authDir, "http-host.json"), 4096)
	if err != nil {
		return nil, err
	}
	identity, err := parseHostIdentity(data)
	if err != nil || id != identity.ID || filepath.Base(s.Path) != "http-clients-"+id+".json" {
		return nil, errors.New("executor ID does not match this HTTP authentication domain")
	}
	if catalog.Path == "" {
		return nil, errors.New("executor requires a separate local Channel catalog")
	}
	if err := requireSeparateDirectories(authDir, filepath.Dir(catalog.Path)); err != nil {
		return nil, err
	}
	release, err := reserveLocalExecution("channelterm-executor-" + id)
	if err != nil {
		return nil, fmt.Errorf("claim designated Host: %w", err)
	}
	authority, err := s.SSHAuthorityDirectory()
	if err == nil {
		err = os.MkdirAll(authority, 0700)
	}
	if err == nil {
		// Reject an authority inside either restorable configuration tree,
		// including a symlink or junction back into those trees.
		for _, dir := range []string{authDir, filepath.Dir(catalog.Path), filepath.Dir(settingsPath)} {
			if err = requireSeparateDirectories(authority, dir); err != nil {
				break
			}
		}
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("isolate authoritative SSH delegations: %w", err), release())
	}
	return sync.OnceValue(release), nil
}

// Verify both ancestry directions after resolving links. This also rejects a
// catalog nested under the authentication domain, whose backup would contain
// both authorities. Both directories must exist to resolve their real paths.
func requireSeparateDirectories(first, second string) error {
	dirs := []string{first, second}
	for i, dir := range dirs {
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return err
		}
		if !info.IsDir() || !filepath.IsAbs(resolved) {
			return errors.New("executor and catalog require existing absolute directories")
		}
		dirs[i] = resolved
	}
	for i, dir := range dirs {
		other, err := os.Stat(dirs[1-i])
		if err != nil {
			return err
		}
		for {
			info, err := os.Stat(dir)
			if err != nil {
				return err
			}
			if os.SameFile(info, other) {
				return errors.New("executor authentication and shared Channel catalog directories must be disjoint")
			}
			parent := filepath.Dir(dir)
			if dir == parent {
				break
			}
			dir = parent
		}
	}
	return nil
}
