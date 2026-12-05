package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"

	"github.com/pkg/sftp"
)

// StageError identifies the failed SSH operation without exposing credentials.
// Stage is identity, dns, connect, host-key, authentication, handshake, shell,
// subsystem, transfer, or liveness. Unwrap preserves cancellation and underlying errors.
type StageError struct {
	Stage string
	Err   error
}

// Error formats the stage and cause, distinguishing cancellation and timeout.
func (e *StageError) Error() string {
	kind := "failed"
	var network net.Error
	if errors.Is(e.Err, context.Canceled) {
		kind = "cancelled"
	} else if errors.Is(e.Err, context.DeadlineExceeded) || errors.As(e.Err, &network) && network.Timeout() {
		kind = "timed out"
	}
	return fmt.Sprintf("SSH %s %s: %v", e.Stage, kind, e.Err)
}

// Unwrap exposes the original error for errors.Is and errors.As.
func (e *StageError) Unwrap() error { return e.Err }

// IsSFTPInterruption reports whether every error is consistent with closing
// a file channel for the given context error. A joined physical disconnect,
// remote status failure or local disk error must retain its own classification.
func IsSFTPInterruption(err, contextErr error) bool {
	switch e := err.(type) {
	case interface{ Unwrap() []error }:
		causes := e.Unwrap()
		for _, cause := range causes {
			if !IsSFTPInterruption(cause, contextErr) {
				return false
			}
		}
		return len(causes) != 0
	case *fs.PathError:
		// A local filesystem failure takes precedence over file-channel teardown.
		return false
	case interface{ Unwrap() error }:
		return IsSFTPInterruption(e.Unwrap(), contextErr)
	default:
		return contextErr != nil && (err == sftp.ErrSSHFxConnectionLost || err == io.EOF ||
			err == io.ErrClosedPipe || errors.Is(err, net.ErrClosed) ||
			errors.Is(err, contextErr))
	}
}

func stageError(stage string, err error) error {
	if err == nil {
		return nil
	}
	var existing *StageError
	if errors.As(err, &existing) {
		return err
	}
	return &StageError{Stage: stage, Err: err}
}
