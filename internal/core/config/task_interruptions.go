package config

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gofrs/flock"
)

// TaskInterruptions stores only the opaque IDs of admitted device tasks that
// could have affected a device. It cannot reconnect, authorize or replay work.
// Independent Hosts sharing a directory keep separate OS locks for active jobs.
type TaskInterruptions struct{ Directory string }

// InterruptedTask describes a job whose owner exited without confirming cleanup.
type InterruptedTask struct {
	ID            string `json:"task_id"`
	State         string `json:"state"`
	DeviceOutcome string `json:"device_outcome"`
}

const maxPendingTasks = 512

var taskMarkerID = regexp.MustCompile(`^(F[TL]-[A-Z2-7]{16,64}|(CMD|BOOT|DBG|RSP)-[a-f0-9]{24})$`)

// DefaultTaskInterruptions returns the record directory for the local Host
// account. Resolving it performs no I/O and creates no credentials.
func DefaultTaskInterruptions() (TaskInterruptions, error) {
	path, err := DefaultHTTPHostPath()
	if err != nil {
		return TaskInterruptions{}, err
	}
	return TaskInterruptions{Directory: filepath.Join(filepath.Dir(path), "transfer-interruptions-v1")}, nil
}

// The directory lock serializes publication, inspection and removal so a
// freshly created marker cannot look abandoned before its owner locks it.
func (s TaskInterruptions) transaction(ctx context.Context, f func() error) error {
	if s.Directory == "" {
		return errors.New("missing task interruption directory")
	}
	return withConfigLock(ctx, filepath.Join(s.Directory, "records"), 0700, f)
}

// ActiveTaskRecord holds the OS lock on an admitted task's marker. Its owner
// calls Finish after confirmed cleanup or Interrupt after losing the executor.
type ActiveTaskRecord struct {
	store    TaskInterruptions
	path     string
	original os.FileInfo
	owner    *flock.Flock
}

// Begin publishes and locks a durable marker before the task can use its device.
func (s TaskInterruptions) Begin(ctx context.Context, id string) (*ActiveTaskRecord, error) {
	if !taskMarkerID.MatchString(id) {
		return nil, errors.New("invalid task record ID")
	}
	path := filepath.Join(s.Directory, id+".pending")
	owner := flock.New(path, flock.SetFlag(os.O_CREATE|os.O_EXCL|os.O_RDWR|os.O_SYNC))
	var original os.FileInfo
	err := s.transaction(ctx, func() error {
		entries, err := os.ReadDir(s.Directory)
		if err != nil {
			return err
		}
		pending := 0
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".pending") {
				pending++
			}
		}
		if pending >= maxPendingTasks {
			return errors.New("task record limit reached; review and acknowledge interrupted tasks")
		}
		locked, err := owner.TryLock()
		if err != nil {
			return err
		}
		if !locked {
			return errors.New("task record already in use")
		}
		original, err = taskMarkerInfo(path)
		if err != nil {
			return errors.Join(err, owner.Close())
		}
		if err := syncDirectory(s.Directory); err != nil {
			return errors.Join(err, owner.Close(), s.removeMarker(path, original))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("record task admission: %w", err)
	}
	return &ActiveTaskRecord{store: s, path: path, original: original, owner: owner}, nil
}

// Finish retires the original marker. Storage failure releases the lock and
// leaves a surviving marker available for independent inspection.
func (r *ActiveTaskRecord) Finish(ctx context.Context) error {
	err := r.store.transaction(ctx, func() error {
		if err := r.owner.Close(); err != nil {
			return err
		}
		return r.store.removeMarker(r.path, r.original)
	})
	return errors.Join(err, r.owner.Close())
}

// Interrupt releases ownership while preserving the marker and unknown outcome.
func (r *ActiveTaskRecord) Interrupt() error {
	return r.owner.Close()
}

func (s TaskInterruptions) removeMarker(path string, original os.FileInfo) error {
	info, err := taskMarkerInfo(path)
	if err != nil {
		return err
	}
	if original != nil && !os.SameFile(info, original) {
		return errors.New("task record was replaced; replacement preserved")
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return syncDirectory(s.Directory)
}

// taskMarkerAbandoned checks an existing, recognized marker under the directory lock.
// Lock availability is authoritative even if another Host has the same PID
// as a previous owner. Inspecting records never acquires device authority.
func taskMarkerAbandoned(path string) (bool, error) {
	if _, err := taskMarkerInfo(path); err != nil {
		return false, err
	}
	probe := flock.New(path, flock.SetFlag(os.O_RDWR))
	free, err := probe.TryLock()
	return free, errors.Join(err, probe.Close())
}

func taskMarkerInfo(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != 0 {
		return nil, errors.New("unrecognized task record; original file preserved")
	}
	return info, nil
}

// List returns interrupted records without exposing active tasks on other
// Hosts. A missing directory is empty. Reading records never removes them.
func (s TaskInterruptions) List(ctx context.Context) ([]InterruptedTask, error) {
	rows := []InterruptedTask{}
	if _, err := os.Stat(s.Directory); errors.Is(err, os.ErrNotExist) {
		return rows, nil
	}
	err := s.transaction(ctx, func() error {
		entries, err := os.ReadDir(s.Directory)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			id, ok := strings.CutSuffix(entry.Name(), ".pending")
			if !ok || !taskMarkerID.MatchString(id) {
				continue
			}
			free, err := taskMarkerAbandoned(filepath.Join(s.Directory, entry.Name()))
			if err != nil {
				return err
			}
			if free {
				rows = append(rows, InterruptedTask{ID: id, State: "interrupted", DeviceOutcome: "unknown"})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// Acknowledge removes one explicitly reviewed interruption. It refuses active
// jobs and unrecognized files. Device data and running processes are untouched.
func (s TaskInterruptions) Acknowledge(ctx context.Context, id string) error {
	if !taskMarkerID.MatchString(id) {
		return errors.New("invalid task record ID")
	}
	path := filepath.Join(s.Directory, id+".pending")
	return s.transaction(ctx, func() error {
		free, err := taskMarkerAbandoned(path)
		if err != nil {
			return err
		}
		if !free {
			return errors.New("task is still active")
		}
		return s.removeMarker(path, nil)
	})
}
