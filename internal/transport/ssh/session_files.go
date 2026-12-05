package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"

	"github.com/akira-init1/ChannelTerm/internal/core/channel"
	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
)

// Connection owns one authenticated SSH socket and its liveness worker.
// The Host admits file uses while the terminal is available. Closing the PTY
// and closing each independently authorized use release distinct references.
type Connection struct {
	client         *liveClient
	mu             sync.Mutex
	refs           int
	admitting      bool
	dedicatedFiles sync.WaitGroup
}

// OpenShellConnection authenticates once and returns the physical owner and
// the independently closable terminal. The terminal holds the first reference.
func (t *Transport) OpenShellConnection(ctx context.Context) (*Connection, channel.Channel, error) {
	var c *Connection
	var pty channel.Channel
	_, err := t.open(ctx, func(client *liveClient) (err error) {
		c = &Connection{client: client, refs: 1, admitting: true}
		pty, err = openShell(c, t.config)
		return err
	})
	if err != nil {
		if pty != nil {
			err = errors.Join(err, pty.Close())
		}
		return nil, nil, err
	}
	return c, pty, nil
}

// VerifyLogin checks a live registration against the freshly loaded trust
// database and the single credential selected for a delegated connection.
// The caller separately pins the endpoint and exact runtime registration.
func (t *Transport) VerifyLogin(c *Connection) error {
	if t.config.LoginKeyFingerprint == "" || c == nil || c.client.serverKey == nil || c.HostFingerprint() != t.config.HostKeyFingerprint ||
		c.client.loginKey != t.config.LoginKeyFingerprint || c.client.User() != t.config.User {
		return errors.New("SSH registration does not match the delegated account and keys")
	}
	select {
	case <-c.Done():
		return errors.New("SSH login connection closed")
	default:
	}
	return t.verifyHostKey(net.JoinHostPort(t.config.Host, strconv.Itoa(t.config.Port)), c.client.RemoteAddr(), c.client.serverKey)
}

// Done signals physical disconnect, independently of PTY closure.
func (c *Connection) Done() <-chan struct{} { return c.client.FileConnectionDone() }

// HostFingerprint identifies the verified public key presented during authentication.
// Rekeying this connection must continue to present the same key.
func (c *Connection) HostFingerprint() string { return c.client.hostFingerprint }

// Disconnect fences future acquisitions and interrupts all of this socket's channels.
// The Host joins admitted tasks separately after requesting cancellation.
func (c *Connection) Disconnect() error {
	c.stopAdmissions()
	err := c.client.Close()
	_ = c.client.Wait()
	c.dedicatedFiles.Wait()
	if errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// HoldDedicatedFile keeps the selected registration alive during an independently
// authenticated file operation. Physical disconnect cancels its context and
// joins cleanup before returning. No SSH subsystem is opened on the PTY socket.
func (c *Connection) HoldDedicatedFile(parent context.Context) (context.Context, func() error, error) {
	c.mu.Lock()
	if !c.admitting || parent.Err() != nil {
		c.mu.Unlock()
		return nil, nil, errors.Join(errors.New("SSH connection is closing"), parent.Err())
	}
	c.refs++
	c.dedicatedFiles.Add(1)
	c.mu.Unlock()
	ctx, cancel := context.WithCancel(parent)
	go func() {
		select {
		case <-c.Done():
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, sync.OnceValue(func() error {
		cancel()
		// The last reference can itself call Disconnect and wait for the group.
		c.dedicatedFiles.Done()
		return c.release()
	}), nil
}

func (c *Connection) stopAdmissions() {
	c.mu.Lock()
	c.admitting = false
	c.mu.Unlock()
}

func (c *Connection) release() error {
	c.mu.Lock()
	c.refs--
	last := c.refs == 0
	c.mu.Unlock()
	if last {
		return c.Disconnect()
	}
	return nil
}

// FileUse holds a single task's reference from admission through cleanup.
// Its private client cannot authenticate or close the parent connection.
type FileUse struct {
	connection     *Connection
	view           *gossh.Client
	mu             sync.Mutex
	opened, closed bool
	once           sync.Once
	closeErr       error
}

// AcquireFileUse reserves local capacity on this exact connection. It performs
// no remote I/O. The caller must Close the use even if preflight fails.
func (c *Connection) AcquireFileUse(ctx context.Context) (*FileUse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.admitting {
		return nil, errors.New("SSH connection is closing")
	}
	v, err := c.client.FileClient(ctx)
	if err != nil {
		return nil, fileChannelError(err)
	}
	c.refs++
	return &FileUse{connection: c, view: v}, nil
}

// Close joins the task's logical client and releases its physical reference once.
func (u *FileUse) Close() error {
	u.once.Do(func() {
		u.mu.Lock()
		u.closed = true
		u.mu.Unlock()
		u.closeErr = errors.Join(u.view.Close(), u.connection.release())
	})
	return u.closeErr
}

// OpenFiles starts the task's file protocol after preflight. The task owns
// this view exclusively and closes Files before releasing its FileUse.
func (u *FileUse) OpenFiles(ctx context.Context, protocol string) (*Files, error) {
	if protocol != "scp" && protocol != "sftp" {
		return nil, errors.New("file protocol must be sftp or scp")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	u.mu.Lock()
	if u.closed || u.opened {
		u.mu.Unlock()
		return nil, errors.New("SSH file use is closed or already opened")
	}
	u.opened = true
	u.mu.Unlock()
	var err error
	client := newLiveClient(u.view, Config{})
	close(client.ready)
	f := &Files{client: client, ctx: ctx, done: make(chan struct{})}
	f.stop = context.AfterFunc(ctx, func() { _ = client.Close(); close(f.done) })
	if protocol == "sftp" {
		f.sftp, err = sftp.NewClient(u.view)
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
