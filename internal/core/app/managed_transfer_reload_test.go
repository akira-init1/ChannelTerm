package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func transferOperator(ctx context.Context) context.Context {
	return WithClientAccess(WithClientIdentity(ctx, session.ClientIdentity{ID: "operator", Kind: "user"}), ClientAccess{Manage: true})
}

func TestReloadFileTransferRevokesActiveAndPublishesWholeGrant(t *testing.T) {
	oldRoot, newRoot := t.TempDir(), t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(oldRoot, "old.txt"), []byte("old"))
	mustWriteDirectoryTestFile(t, filepath.Join(newRoot, "new.txt"), []byte("new"))
	a := managedTestApplication(t, oldRoot, fileServer(t, true))
	a.configPath = filepath.Join(t.TempDir(), "config.toml")
	server := managedFileServer(t, 1<<30, false)
	profile := config.FileTransferSSH{User: server.User, Host: server.Host, Port: server.Port, PrivateKey: server.PrivateKeyPath, KnownHosts: server.KnownHostsPath}
	file := config.File{FileTransfer: config.FileTransfer{Root: newRoot, SSH: map[string]config.FileTransferSSH{"board": profile, "added": profile}}}
	if err := config.Save(a.configPath, file); err != nil {
		t.Fatal(err)
	}
	ctx := WithLocalOperator(t.Context())
	operator := transferOperator(ctx)
	q := TransferRequest{RequestID: "original", Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"old.txt"}, Destination: "/old.txt"}
	started, err := a.StartFileTransfer(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := a.ReloadFileTransferConfig(operator); err != nil {
				t.Errorf("reload with active transfer: %v", err)
			}
			if retry, err := a.StartFileTransfer(ctx, q); err != nil || retry.ID != started.ID || retry.StopReason != "permission_revoked" {
				t.Errorf("retry lost revoked transfer: %+v, %v", retry, err)
			}
		})
	}
	wg.Wait()
	if stopped, err := a.FileTransferStatus(ctx, started.ID, false, 10*time.Second); err != nil || stopped.State != "cancelled" {
		t.Fatalf("cancel: %+v, %v", stopped, err)
	}
	if err := a.ReloadFileTransferConfig(operator); err != nil {
		t.Fatal(err)
	}
	// Every rejected candidate must preserve both the published root and profiles.
	for _, invalid := range []config.FileTransfer{
		{Root: "relative"}, {Root: filepath.Join(oldRoot, "missing")}, {Root: filepath.Join(oldRoot, "old.txt")},
		{Root: oldRoot, SSH: map[string]config.FileTransferSSH{"broken": {}}},
	} {
		if err := config.Save(a.configPath, config.File{FileTransfer: invalid}); err != nil {
			t.Fatal(err)
		}
		if err := a.ReloadFileTransferConfig(operator); err == nil {
			t.Fatal("accepted invalid candidate")
		}
	}
	for _, name := range []string{"added", "board"} {
		q.RequestID, q.SSHProfile, q.Sources, q.Destination = name, name, []string{"new.txt"}, "/"+name
		if status := managedWait(t, a, ctx, q); status.State != "completed" {
			t.Fatalf("new grant: %+v", status)
		}
	}
	if err := os.WriteFile(a.configPath, []byte("[connection]\ndefault_policy='ask'"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.ReloadFileTransferConfig(operator); err != nil {
		t.Fatal(err)
	}
	if retained, err := a.StartFileTransfer(ctx, q); err != nil || retained.State != "completed" {
		t.Fatalf("retained retry: %+v, %v", retained, err)
	}
	q.RequestID = "disabled"
	if _, err := a.StartFileTransfer(ctx, q); err == nil {
		t.Fatal("admitted a new task after grant removal")
	}
}

func TestFileTransferReloadRequiresAuthenticatedHumanManagement(t *testing.T) {
	a := &Application{}
	ctx := t.Context()
	human := WithClientIdentity(ctx, session.ClientIdentity{Kind: "user", ID: "human"})
	agent := WithClientIdentity(ctx, session.ClientIdentity{Kind: "agent", ID: "agent"})
	child := WithClientIdentity(ctx, session.ClientIdentity{Kind: "user", ID: "human", ParentInstanceID: "parent"})
	for _, denied := range []context.Context{ctx, human, WithClientAccess(human, ClientAccess{Write: true}), WithClientAccess(agent, ClientAccess{Manage: true}), WithClientAccess(child, ClientAccess{Manage: true})} {
		if err := a.ReloadFileTransferConfig(denied); !errors.Is(err, ErrClientPermissionDenied) {
			t.Fatalf("expected permission denial before reading configuration, got %v", err)
		}
	}
}

func TestRevocationPublishesDuringCleanupAndPreservesOtherProfile(t *testing.T) {
	a := managedTestApplication(t, t.TempDir(), fileServer(t, true))
	a.configPath = filepath.Join(t.TempDir(), "config.toml")
	settings := a.transfers.settings
	settings.SSH["removed"] = settings.SSH["board"]
	settings.SSH["kept"] = settings.SSH["board"]
	register := func(profile string) (*transferRun, context.Context) {
		ctx, cancel := context.WithCancel(t.Context())
		run := &transferRun{
			request: TransferRequest{SSHProfile: profile, Transport: "sftp"},
			status:  TransferStatus{ID: profile, State: "running", Bytes: 4096},
			cancel:  cancel, done: make(chan struct{}),
		}
		return run, ctx
	}
	removed, removedCtx := register("removed")
	kept, keptCtx := register("kept")
	a.transfers.runs = map[string]*transferRun{"removed": removed, "kept": kept}
	defer close(removed.done)
	defer close(kept.done)
	next := config.FileTransfer{Root: settings.Root, SSH: map[string]config.FileTransferSSH{"kept": settings.SSH["kept"]}}
	publish := func(grants config.FileTransfer) {
		t.Helper()
		if err := config.Save(a.configPath, config.File{FileTransfer: grants}); err != nil {
			t.Fatal(err)
		}
		result := make(chan error, 1)
		go func() { result <- a.ReloadFileTransferConfig(transferOperator(t.Context())) }()
		select {
		case err := <-result:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("publication waited for an unfinished worker")
		}
	}
	publish(next)
	publish(settings)
	if removedCtx.Err() != context.Canceled || keptCtx.Err() != nil {
		t.Fatalf("removed=%v kept=%v", removedCtx.Err(), keptCtx.Err())
	}
	s := removed.snapshot()
	if s.State != "running" || s.StopReason != "permission_revoked" || s.Bytes != 4096 || kept.snapshot().StopReason != "" {
		t.Fatalf("unexpected cleanup state: removed=%+v kept=%+v", s, kept.snapshot())
	}
}

func TestFileTransferAdmissionRacingReload(t *testing.T) {
	root := t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(root, "payload"), []byte("fixture"))
	a := managedTestApplication(t, root, fileServer(t, true))
	a.configPath = filepath.Join(t.TempDir(), "config.toml")
	enabled := config.File{FileTransfer: a.transfers.settings}
	ctx := WithLocalOperator(t.Context())
	operator := transferOperator(ctx)
	for i := range 12 {
		if err := config.Save(a.configPath, enabled); err != nil {
			t.Fatal(err)
		}
		if err := a.ReloadFileTransferConfig(operator); err != nil {
			t.Fatal(err)
		}
		if err := config.Save(a.configPath, config.File{}); err != nil {
			t.Fatal(err)
		}
		gate := make(chan struct{})
		reload := make(chan error, 1)
		go func() {
			<-gate
			reload <- a.ReloadFileTransferConfig(operator)
		}()
		close(gate)
		status, startErr := a.StartFileTransfer(ctx, TransferRequest{RequestID: fmt.Sprint(i), Direction: "send", Transport: "sftp",
			SSHProfile: "board", Sources: []string{"payload"}, Destination: "/payload"})
		reloadErr := <-reload
		// Admission either loses the race or returns the exact worker that
		// publication fenced. Disabling the grant always succeeds.
		if startErr == nil {
			if reloadErr != nil {
				t.Fatalf("admitted job but reload returned %v", reloadErr)
			}
			if stopped, err := a.FileTransferStatus(ctx, status.ID, false, 10*time.Second); err != nil || stopped.State != "cancelled" || stopped.StopReason != "permission_revoked" {
				t.Fatalf("cancel: %+v %v", stopped, err)
			}
		} else if reloadErr != nil || !strings.Contains(startErr.Error(), "disabled") {
			t.Fatalf("start %v, reload %v", startErr, reloadErr)
		}
	}
}
