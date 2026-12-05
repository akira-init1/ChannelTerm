package command

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/gofrs/flock"
)

const lifecycleSegmentBytes = 256 * 1024

var errIdleExit = errors.New("host idle timeout")
var lifecycleReference = regexp.MustCompile(`^(SER|SSH|TELNET|SESSION)-[0-9]{1,20}$`)

type hostLifecycleKey struct{}
type hostSignal struct{ name string }

func (s hostSignal) Error() string { return s.name }

// lifecycleRecord contains no free-form client input, endpoint, error text or payload.
type lifecycleRecord struct {
	Time            time.Time     `json:"time"`
	PID             int           `json:"pid"`
	Event           string        `json:"event"`
	Reason          string        `json:"reason,omitempty"`
	Errno           syscall.Errno `json:"errno,omitempty"`
	Reference       string        `json:"session,omitempty"`
	Instance        string        `json:"instance,omitempty"`
	Origin          string        `json:"origin,omitempty"`
	SessionMS       *int64        `json:"session_timeout_ms,omitempty"`
	ExitMS          *int64        `json:"exit_timeout_ms,omitempty"`
	ReleaseOnDetach *bool         `json:"release_on_detach,omitempty"`
}

type hostLifecycle struct {
	mu        sync.Mutex
	directory string
	fallback  io.Writer
}

func newHostLifecycle(fallback io.Writer) *hostLifecycle {
	log := &hostLifecycle{fallback: fallback}
	if identity, err := config.DefaultHTTPHostPath(); err == nil {
		log.directory = filepath.Join(filepath.Dir(identity), "diagnostics")
	}
	return log
}

func (l *hostLifecycle) observe(e app.LifecycleEvent) {
	ref := e.Reference
	if !lifecycleReference.MatchString(ref) {
		ref = ""
	}
	l.record(lifecycleRecord{Event: e.Type, Reason: e.Reason, Reference: ref, Instance: e.InstanceID, ExitMS: e.ExitTimeoutMS})
}

func (l *hostLifecycle) record(r lifecycleRecord) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	r.Time = time.Now().UTC()
	r.PID = os.Getpid()
	data, err := json.Marshal(r)
	if err != nil {
		return
	}
	line := append(data, '\n')
	if err = l.append(line); err != nil && l.fallback != nil {
		_, _ = l.fallback.Write(line)
	}
}

// append serializes rotation across independent HTTP Hosts sharing an identity
// directory. On contention or storage failure the sanitized record goes to stderr.
func (l *hostLifecycle) append(line []byte) error {
	if l.directory == "" {
		return os.ErrNotExist
	}
	if err := os.MkdirAll(l.directory, 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(l.directory, "host-lifecycle.lock"))
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	ok, err := lock.TryLockContext(ctx, 5*time.Millisecond)
	if err != nil {
		return err
	}
	if !ok {
		return os.ErrDeadlineExceeded
	}
	defer lock.Unlock()
	root, err := os.OpenRoot(l.directory)
	if err != nil {
		return err
	}
	defer root.Close()
	const name = "host-lifecycle.jsonl"
	info, err := root.Stat(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info != nil && info.Size()+int64(len(line)) > lifecycleSegmentBytes {
		if err = root.Rename(name, name+".1"); err != nil {
			return err
		}
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(line)
	return errors.Join(err, f.Close())
}

// finish joins signal observation and records the final outcome after all Host cleanup.
func (l *hostLifecycle) finish(parent context.Context, run *context.Context, stage *string, result *error) func() {
	// Join the signal observation even when startup or cleanup finishes immediately.
	signalLogged := make(chan struct{})
	observeSignal := func() {
		var sig hostSignal
		if errors.As(context.Cause(parent), &sig) {
			l.record(lifecycleRecord{Event: "host_signal", Reason: sig.name})
		}
		close(signalLogged)
	}
	stopObserver := context.AfterFunc(parent, observeSignal)
	return func() {
		if stopObserver() {
			observeSignal()
		} else {
			<-signalLogged
		}
		if p := recover(); p != nil {
			l.record(lifecycleRecord{Event: "host_error", Reason: "panic"})
			panic(p)
		}
		switch {
		case *result != nil:
			l.record(lifecycleRecord{Event: "host_error", Reason: *stage})
		case errors.Is(context.Cause(*run), errIdleExit):
			l.record(lifecycleRecord{Event: "host_exit", Reason: "idle_timeout"})
		default:
			var sig hostSignal
			reason := "service_stopped"
			if errors.As(context.Cause(parent), &sig) {
				reason = "signal"
			} else if parent.Err() != nil {
				reason = "context_cancelled"
			}
			l.record(lifecycleRecord{Event: "host_exit", Reason: reason})
		}
	}
}
