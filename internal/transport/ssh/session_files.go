package ssh

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/akira-init1/ChannelTerm/internal/core/channel"
	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
)

// ShellTransport binds the file capability to one connected terminal. The
// Session's Connect is one-shot. A second Connect cannot replace the grant's
// connection. The PTY Channel retains ownership of the underlying socket.
type ShellTransport struct {
	*Transport
	owner atomic.Pointer[liveClient]
}

// Connect establishes the PTY and records its authenticated client only after
// shell setup succeeds. The caller owns the returned Channel.
func (s *ShellTransport) Connect(ctx context.Context) (channel.Channel, error) {
	ch, err := s.Transport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if !s.owner.CompareAndSwap(nil, ch.(*shellChannel).client) {
		_ = ch.Close()
		return nil, errors.New("SSH Session transport already has a connection")
	}
	return ch, nil
}

// ConnectionDone closes when the authenticated socket disconnects locally or remotely.
// A Session publishes this capability only after Connect has succeeded.
func (s *ShellTransport) ConnectionDone() <-chan struct{} { return s.owner.Load().FileConnectionDone() }

// OpenSessionFiles opens file channels on this PTY's exact connection. The
// context and Files.Close control only this file operation. No credentials
// are requested and no reconnection is attempted.
func (s *ShellTransport) OpenSessionFiles(ctx context.Context, protocol string) (*Files, error) {
	if protocol != "scp" && protocol != "sftp" {
		return nil, errors.New("file protocol must be sftp or scp")
	}
	owner := s.owner.Load()
	if owner == nil {
		return nil, errors.New("SSH Session has no authenticated connection")
	}
	v, err := owner.FileClient(ctx)
	if err != nil {
		return nil, fileChannelError(err)
	}
	client := newLiveClient(v, Config{})
	close(client.ready)
	f := &Files{client: client, ctx: ctx, done: make(chan struct{})}
	f.stop = context.AfterFunc(ctx, func() { _ = client.Close(); close(f.done) })
	if protocol == "sftp" {
		f.sftp, err = sftp.NewClient(v)
		if err != nil {
			return nil, errors.Join(stageError("subsystem", fileChannelError(err)), f.Close(), ctx.Err())
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

// The RFC reason is authoritative for resource shortage. OpenSSH also uses a
// generic channel-open failure for some session limits, so retain the cause.
func fileChannelError(err error) error {
	var rejected *gossh.OpenChannelError
	if !errors.As(err, &rejected) {
		return err
	}
	if rejected.Reason == gossh.ResourceShortage {
		return fmt.Errorf("SSH file channel capacity exhausted: %w", err)
	}
	return fmt.Errorf("SSH file channel rejected; check the server channel policy and concurrent session limit: %w", err)
}
