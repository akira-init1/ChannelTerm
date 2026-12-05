package command

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	initmcp "github.com/akira-init1/ChannelTerm/internal/init/mcp"
	"github.com/gofrs/flock"
)

// desktopRepairJournal identifies one file publication. It contains no credential.
type desktopRepairJournal struct {
	Version                                int
	Path, Before, After, Endpoint, AgentID string
}

type desktopRepairResult struct {
	State string `json:"state"`
}

// desktopRepairCoordinator serializes local configuration writes across windows and processes.
type desktopRepairCoordinator struct{ journal string }

func (c *desktopRepairCoordinator) locked(ctx context.Context, work func() (desktopRepairResult, error)) (desktopRepairResult, error) {
	if err := os.MkdirAll(filepath.Dir(c.journal), 0700); err != nil {
		return desktopRepairResult{}, errors.New("repair state directory is unavailable")
	}
	lock := flock.New(c.journal + ".lock")
	locked, err := lock.TryLockContext(ctx, 20*time.Millisecond)
	if err != nil || !locked {
		return desktopRepairResult{}, errors.New("another repair is active or cancellation was requested")
	}
	defer lock.Close()
	return work()
}

func (c *desktopRepairCoordinator) apply(ctx context.Context, plan *initmcp.RepairPlan, endpoint, id, expected string, replace bool) (desktopRepairResult, error) {
	return c.locked(ctx, func() (desktopRepairResult, error) {
		if _, err := os.Lstat(c.journal); !errors.Is(err, os.ErrNotExist) {
			return desktopRepairResult{State: "recovery_required"}, errors.New("review pending repair")
		}
		if plan.Fingerprint != expected {
			return desktopRepairResult{}, errors.New("configuration changed")
		}
		if plan.Existing && !replace {
			return desktopRepairResult{State: "preserved"}, nil
		}
		after, err := plan.ReplacementFingerprint()
		if err != nil {
			return desktopRepairResult{}, err
		}
		record := desktopRepairJournal{2, plan.Path, expected, after, endpoint, id}
		if err := writeDesktopRepairJournal(c.journal, record); err != nil {
			return desktopRepairResult{}, err
		}
		if err := ctx.Err(); err != nil {
			return desktopRepairResult{State: "recovery_required"}, err
		}
		if err := plan.Apply(expected); err != nil {
			return desktopRepairResult{State: "recovery_required"}, err
		}
		if err := os.Remove(c.journal); err != nil {
			return desktopRepairResult{State: "recovery_required"}, err
		}
		return desktopRepairResult{State: "applied"}, nil
	})
}

// recover reconciles only the exact file and identity approved in the owning window.
// Unrecognized journals and concurrent user edits require manual inspection.
func (c *desktopRepairCoordinator) recover(ctx context.Context, path, endpoint, id string) (desktopRepairResult, error) {
	if _, err := os.Lstat(c.journal); errors.Is(err, os.ErrNotExist) {
		return desktopRepairResult{State: "none"}, nil
	}
	return c.locked(ctx, func() (desktopRepairResult, error) {
		pending := desktopRepairResult{State: "recovery_required"}
		info, err := os.Lstat(c.journal)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
			return pending, errors.New("invalid recovery record")
		}
		f, err := os.Open(c.journal)
		if err != nil {
			return pending, err
		}
		data, err := io.ReadAll(io.LimitReader(f, 16385))
		err = errors.Join(err, f.Close())
		var j desktopRepairJournal
		if err != nil || len(data) > 16384 || json.Unmarshal(data, &j) != nil || j.Version != 2 || j.Path != path || j.Endpoint != endpoint || j.AgentID != id {
			return pending, errors.New("manual review required")
		}
		actual, err := initmcp.RepairFingerprint(path)
		if err != nil {
			return pending, err
		}
		state := "rolled_back"
		switch actual {
		case j.After:
			state = "recovered_applied"
		case j.Before:
		default:
			return pending, errors.New("file changed after interruption")
		}
		if err := os.Remove(c.journal); err != nil {
			return pending, err
		}
		return desktopRepairResult{State: state}, nil
	})
}

func writeDesktopRepairJournal(path string, journal desktopRepairJournal) error {
	data, err := json.Marshal(journal)
	if err != nil {
		return errors.New("repair state could not be encoded")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".mcp-repair-*.tmp")
	if err != nil {
		return errors.New("repair recovery state cannot be created")
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(0600); err != nil {
		return errors.New("repair recovery permissions cannot be set")
	}
	if _, err := file.Write(data); err != nil {
		return errors.New("repair recovery state cannot be written")
	}
	if err := file.Sync(); err != nil {
		return errors.New("repair recovery state cannot be synchronized")
	}
	if err := file.Close(); err != nil {
		return errors.New("repair recovery state cannot be closed")
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return errors.New("repair recovery state cannot be published")
	}
	return nil
}
