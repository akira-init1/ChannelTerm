package ssh

import (
	"context"
	"strings"
	"sync"
	"time"
)

// The attempt belongs to the live shell. Detaching one viewer cancels only
// its wait. Even an unsupported server gets at most one extra channel request.
type hostnameLookup struct {
	start    sync.Once
	ready    chan struct{}
	finished chan struct{}
	name     string
}

// Hostname runs only the literal hostname command on a separate non-PTY
// channel. Failures, cancellation and untrusted output yield an empty name.
func (s *shellChannel) Hostname(ctx context.Context) string {
	if ctx.Err() != nil {
		return ""
	}
	lookup := &s.hostname
	lookup.start.Do(func() {
		lookup.ready = make(chan struct{})
		lookup.finished = make(chan struct{})
		go s.lookupHostname()
	})
	select {
	case <-ctx.Done():
	case <-s.client.stopped:
	case <-lookup.ready:
		return lookup.name
	}
	return ""
}

func (s *shellChannel) lookupHostname() {
	defer close(s.hostname.finished)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// NewSession has no cancellation API. Release viewers at the deadline
	// even if channel open is stuck. Never close the shared TCP connection.
	var once sync.Once
	publish := func(name string) {
		once.Do(func() {
			s.hostname.name = name
			close(s.hostname.ready)
		})
	}
	stop := context.AfterFunc(ctx, func() { publish("") })
	defer stop()
	defer publish("")

	probe, err := s.client.NewSession()
	if err != nil {
		return
	}
	closeProbe := sync.OnceFunc(func() { _ = probe.Close() })
	defer closeProbe()
	stopClose := context.AfterFunc(ctx, closeProbe)
	defer stopClose()
	if ctx.Err() != nil {
		return
	}
	stdout := &boundedCommandOutput{}
	probe.Stdout = stdout
	if err := probe.Run("hostname"); err != nil || stdout.overflow || ctx.Err() != nil {
		return
	}
	publish(parseHostname(string(stdout.data)))
}

// Accept a single short machine name or FQDN. Never pass banners, prompt
// text, escape sequences or the footer separator through as metadata.
func parseHostname(output string) string {
	name := strings.TrimSuffix(output, "\n")
	name = strings.TrimSuffix(name, "\r")
	if len(name) == 0 || len(name) > 253 {
		return ""
	}
	for _, part := range strings.Split(name, ".") {
		if len(part) == 0 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return ""
		}
		for _, c := range part {
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
				continue
			}
			return ""
		}
	}
	return name
}

// Close interrupts the underlying SSH connection before joining any pending
// lookup. Consuming start prevents a concurrent late lookup from starting.
func (s *shellChannel) Close() error {
	err := s.Stream.Close()
	s.hostname.start.Do(func() {})
	if done := s.hostname.finished; done != nil {
		<-done
	}
	return err
}
