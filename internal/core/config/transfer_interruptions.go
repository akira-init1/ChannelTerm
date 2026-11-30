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

// TransferInterruptions stores only the opaque IDs of managed transfers that
// could have affected a device. It cannot reconnect, authorize or replay work.
// Independent Hosts sharing a directory keep separate OS locks for active jobs.
type TransferInterruptions struct{ Directory string }

// InterruptedTransfer describes a job whose owner exited without confirming cleanup.
type InterruptedTransfer struct {
	ID            string `json:"transfer_id"`
	State         string `json:"state"`
	DeviceOutcome string `json:"device_outcome"`
}

const maxPendingTransfers = 512

var transferMarkerID = regexp.MustCompile(`^FT-[A-Z2-7]{16,64}$`)

// DefaultTransferInterruptions returns the record directory for the local Host
// account. Resolving it performs no I/O and creates no credentials.
func DefaultTransferInterruptions() (TransferInterruptions, error) {
	path, err := DefaultHTTPHostPath()
	if err != nil {
		return TransferInterruptions{}, err
	}
	return TransferInterruptions{Directory: filepath.Join(filepath.Dir(path), "transfer-interruptions-v1")}, nil
}

// The directory lock serializes publication, inspection and removal so a
// freshly created marker cannot look abandoned before its owner locks it.
func (s TransferInterruptions) transaction(ctx context.Context, f func() error) error {
	if s.Directory == "" {
		return errors.New("missing transfer interruption directory")
	}
	return withConfigLock(ctx, filepath.Join(s.Directory, "records"), 0700, f)
}

// Begin publishes a durable marker before a worker can use its device. The
// caller owns the returned finish function and invokes it once after cleanup.
func (s TransferInterruptions) Begin(ctx context.Context, id string) (finish func(context.Context) error, err error) {
	if !transferMarkerID.MatchString(id) {
		return nil, errors.New("invalid transfer record ID")
	}
	path := filepath.Join(s.Directory, id+".pending")
	owner := flock.New(path, flock.SetFlag(os.O_CREATE|os.O_EXCL|os.O_RDWR|os.O_SYNC))
	var original os.FileInfo
	err = s.transaction(ctx, func() error {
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
		if pending >= maxPendingTransfers {
			return errors.New("transfer record limit reached; review and acknowledge interrupted transfers")
		}
		locked, err := owner.TryLock()
		if err != nil {
			return err
		}
		if !locked {
			return errors.New("transfer record already in use")
		}
		original, err = transferMarkerInfo(path)
		if err != nil {
			return errors.Join(err, owner.Close())
		}
		if err := syncDirectory(s.Directory); err != nil {
			return errors.Join(err, owner.Close(), s.removeMarker(path, original))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("record transfer admission: %w", err)
	}
	return func(ctx context.Context) error {
		err := s.transaction(ctx, func() error {
			if err := owner.Close(); err != nil {
				return err
			}
			return s.removeMarker(path, original)
		})
		// Even on storage failure the finished worker releases its OS lock.
		// A surviving record then conservatively reports an unknown outcome.
		return errors.Join(err, owner.Close())
	}, nil
}

func (s TransferInterruptions) removeMarker(path string, original os.FileInfo) error {
	info, err := transferMarkerInfo(path)
	if err != nil {
		return err
	}
	if original != nil && !os.SameFile(info, original) {
		return errors.New("transfer record was replaced; replacement preserved")
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return syncDirectory(s.Directory)
}

// transferMarkerAbandoned checks an existing, recognized marker under the directory lock.
// Lock availability is authoritative even if another Host has the same PID
// as a previous owner. Inspecting records never acquires device authority.
func transferMarkerAbandoned(path string) (bool, error) {
	if _, err := transferMarkerInfo(path); err != nil {
		return false, err
	}
	probe := flock.New(path, flock.SetFlag(os.O_RDWR))
	free, err := probe.TryLock()
	return free, errors.Join(err, probe.Close())
}

func transferMarkerInfo(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != 0 {
		return nil, errors.New("unrecognized transfer record; original file preserved")
	}
	return info, nil
}

// List returns interrupted records without exposing active transfers on other
// Hosts. A missing directory is empty. Reading records never removes them.
func (s TransferInterruptions) List(ctx context.Context) ([]InterruptedTransfer, error) {
	rows := []InterruptedTransfer{}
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
			if !ok || !transferMarkerID.MatchString(id) {
				continue
			}
			free, err := transferMarkerAbandoned(filepath.Join(s.Directory, entry.Name()))
			if err != nil {
				return err
			}
			if free {
				rows = append(rows, InterruptedTransfer{ID: id, State: "interrupted", DeviceOutcome: "unknown"})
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
func (s TransferInterruptions) Acknowledge(ctx context.Context, id string) error {
	if !transferMarkerID.MatchString(id) {
		return errors.New("invalid transfer record ID")
	}
	path := filepath.Join(s.Directory, id+".pending")
	return s.transaction(ctx, func() error {
		free, err := transferMarkerAbandoned(path)
		if err != nil {
			return err
		}
		if !free {
			return errors.New("transfer is still active")
		}
		return s.removeMarker(path, nil)
	})
}
