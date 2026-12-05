package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
)

func TestManagedSFTPOutcome(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, dialErr := (&net.Dialer{}).DialContext(cancelled, "tcp", "127.0.0.1:1")
	if !errors.Is(dialErr, context.Canceled) {
		t.Fatalf("expected a cancelled dial: %v", dialErr)
	}
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	lost := errors.Join(sftp.ErrSSHFxConnectionLost, fmt.Errorf("send packet: %w", io.EOF))
	for _, tc := range []struct {
		name, state, detail string
		ctx                 context.Context
		err                 error
	}{
		{"late cancel", "completed", "", cancelled, nil},
		{"local cancel", "cancelled", "context canceled", cancelled, lost},
		{"cancel during connect", "cancelled", "context canceled", cancelled, errors.Join(context.Canceled, dialErr)},
		{"deadline", "failed", "deadline exceeded", expired, lost},
		{"peer subsystem closed", "failed", "connection lost", t.Context(), lost},
		{"physical disconnect", "failed", errSSHConnectionClosed.Error(), cancelled, errors.Join(lost, errSSHConnectionClosed)},
		{"server refused write", "failed", "permission", cancelled, errors.Join(sftp.ErrSSHFxPermissionDenied, lost)},
		{"disk failure and cancellation", "failed", fs.ErrPermission.Error(), cancelled, errors.Join(context.Canceled, fs.ErrPermission, lost)},
		{"filesystem EOF", "failed", "disk-file", cancelled, &fs.PathError{Op: "read", Path: "disk-file", Err: io.EOF}},
		{"independent deadline", "failed", "deadline exceeded", cancelled, errors.Join(context.DeadlineExceeded, lost)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := transferRun{request: TransferRequest{Transport: "sftp"}}
			state, detail := run.outcome(tc.ctx, tc.err)
			if state != tc.state || !strings.Contains(detail, tc.detail) {
				t.Fatalf("outcome = %q, %q", state, detail)
			}
		})
	}
}

type gatedSFTPReplies struct {
	io.ReadWriteCloser
	beforeReply func()
}

func (c gatedSFTPReplies) Write(p []byte) (int, error) {
	c.beforeReply()
	return c.ReadWriteCloser.Write(p)
}

func TestManagedSFTPCancelDuringBody(t *testing.T) {
	for _, tc := range []struct {
		name, direction string
		retire          bool
	}{
		{"send", "send", false},
		{"receive", "receive", false},
		{"retire uploader after request ends", "send", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			direction := tc.direction
			root := t.TempDir()
			mustWriteDirectoryTestFile(t, filepath.Join(root, "source"), make([]byte, 256<<10))
			h := sftp.InMemHandler()
			h.FileCmd = managedStorageLister{FileCmder: h.FileCmd, blocks: 1 << 30}
			var armed atomic.Bool
			var run *transferRun
			ready, blocked, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var hit sync.Once
			// Hold a real reply only after a body chunk was acknowledged. Leave it
			// blocked until the client has joined its workers and published a result.
			beforeReply := func() {
				if armed.Load() {
					<-ready
					if run != nil && run.snapshot().CurrentBytes > 0 {
						hit.Do(func() { close(blocked) })
						<-release
					}
				}
			}
			cfg := fileServerWithHandler(t, false, func(ch gossh.Channel) {
				server := sftp.NewRequestServer(gatedSFTPReplies{ch, beforeReply}, h)
				_ = server.Serve()
				_ = server.Close()
			})
			a := managedTestApplication(t, root, cfg)
			defer close(release)
			ctx := WithLocalOperator(t.Context())
			var retire func()
			var finishRequest func()
			if tc.retire {
				store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
				agent, token, err := store.AddAgent("private", "Uploader")
				if err != nil {
					t.Fatal(err)
				}
				if err := store.SetWriteAllowed(agent.ID, true); err != nil {
					t.Fatal(err)
				}
				host := NewHostCredentials(store)
				ctx, finishRequest, err = host.Authenticate(t.Context(), token)
				if err != nil || ctx == nil {
					t.Fatal("authentication failed", err)
				}
				grantTestProfileUpload(t, a, ctx)
				retire = func() {
					t.Helper()
					if _, err := host.ManageAgent(transferOperator(t.Context()), AgentRequest{Action: "revoke", ID: agent.ID}); err != nil {
						t.Fatal(err)
					}
				}
			}
			q := TransferRequest{RequestID: "upload", SSHProfile: "board", Transport: "sftp", Direction: "send", Sources: []string{"source"}, Destination: "/remote"}
			if direction == "receive" {
				if s := managedWait(t, a, ctx, q); s.State != "completed" {
					t.Fatal(s)
				}
				q.RequestID, q.Direction, q.Sources, q.Destination = "download", "receive", []string{"/remote"}, "received"
			}
			armed.Store(true)
			started, err := a.StartFileTransfer(ctx, q)
			if err == nil {
				a.transfers.mu.Lock()
				run = a.transfers.runs[started.ID]
				a.transfers.mu.Unlock()
			}
			close(ready)
			if err != nil {
				t.Fatal(err)
			}
			if finishRequest != nil {
				finishRequest()
			}
			select {
			case <-blocked:
			case <-time.After(5 * time.Second):
				t.Fatal("SFTP body did not reach the reply gate")
			}
			var s TransferStatus
			if retire != nil {
				retire()
				select {
				case <-run.done:
				case <-time.After(5 * time.Second):
					t.Fatal("retired worker did not finish cleanup")
				}
				s = run.snapshot()
				if s.StopReason != "permission_revoked" || s.Phase != "finished" {
					t.Fatalf("missing final revocation state: %+v", s)
				}
			} else {
				s, err = a.FileTransferStatus(ctx, started.ID, true, 5*time.Second)
			}
			if err != nil || s.State != "cancelled" || s.CurrentBytes == 0 {
				t.Fatalf("body cancellation: %+v, %v", s, err)
			}
			if direction == "receive" {
				if _, err := os.Stat(filepath.Join(root, "received")); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("partial download published: %v", err)
				}
			}
		})
	}
}
