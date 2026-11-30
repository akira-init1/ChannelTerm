package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// ErrFileTransfersActive means reload would change grants while an admitted
// task is still running or cleaning up.
var ErrFileTransfersActive = errors.New("managed file transfers are active; wait for them to finish before reloading")

// ReloadFileTransferConfig replaces only the managed transfer grant from the
// Host's startup path. Only authenticated human management requests qualify.
// Validation performs local I/O outside the admission lock. A second idle check
// under that lock fences tasks admitted during validation and Host shutdown.
func (a *Application) ReloadFileTransferConfig(ctx context.Context) error {
	user := ClientIdentityFromContext(ctx)
	access, ok := ctx.Value(clientAccessKey{}).(ClientAccess)
	if !ok || !access.Manage || user.ID == "" || user.Kind != "user" {
		return ErrClientPermissionDenied
	}
	c := &a.transfers
	c.reload.Lock()
	defer c.reload.Unlock()
	c.mu.Lock()
	err := c.canReloadLocked(ctx)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	candidate, err := config.LoadFileTransfer(a.configPath)
	if err != nil {
		return fmt.Errorf("read file transfer configuration: %w", err)
	}
	if candidate.Root != "" {
		if !filepath.IsAbs(candidate.Root) {
			return errors.New("file_transfer.root must be an absolute Host directory")
		}
		root, err := os.OpenRoot(candidate.Root)
		if err != nil {
			return fmt.Errorf("open file_transfer.root: %w", err)
		}
		if err := root.Close(); err != nil {
			return err
		}
	}
	for name, profile := range candidate.SSH {
		if strings.TrimSpace(name) == "" {
			return errors.New("file transfer SSH profile requires a name")
		}
		if _, err := managedSSHTransport(profile); err != nil {
			return fmt.Errorf("invalid file transfer SSH profile %q: %w", name, err)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.canReloadLocked(ctx); err != nil {
		return err
	}
	live, err := a.resolveLiveSSHGrants(candidate)
	if err != nil {
		return err
	}
	c.live = live
	c.settings = candidate
	return nil
}

func (c *transferCoordinator) canReloadLocked(ctx context.Context) error {
	if c.closed {
		return errors.New("file transfer service is closed")
	}
	for _, run := range c.runs {
		select {
		case <-run.done:
		default:
			return ErrFileTransfersActive
		}
	}
	return ctx.Err()
}
