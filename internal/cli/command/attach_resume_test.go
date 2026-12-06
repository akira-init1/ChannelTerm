package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

type checkpointShortcutSession struct {
	eventReportingAttachSession
	target   mcpListedSession
	calls    int
	change   bool
	leaseErr error
}

type checkpointOutputFailure struct{}

func (checkpointOutputFailure) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func (s *checkpointShortcutSession) fileTransferTarget(context.Context) (string, mcpListedSession, error) {
	s.calls++
	target := s.target
	if s.change && s.calls > 1 {
		target.Endpoint = "different-port"
	}
	return defaultMCPEndpoint, target, nil
}
func (s *checkpointShortcutSession) AcquireFileTransferLease(context.Context) error {
	return s.leaseErr
}
func (*checkpointShortcutSession) ReleaseFileTransferLease(context.Context) error { return nil }

func isolateShortcutCheckpoints(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	for _, key := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(key, directory)
	}
	root, err := config.DefaultTransferPath()
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestAttachTransferDraftPropagatesReviewedWireAndCheckpoint(t *testing.T) {
	var out bytes.Buffer
	f := &fakeAttachSession{}
	pump := filePageInput("1\r", "l=firmware.bin\r", "k+\r", "w=raw\r", "m=files\r", "a\r", "m=tar\r", "a\r", "y\r")
	d := newAttachInputDispatcherWithPump(t.Context(), pump, f, func(p []byte) error { _, err := out.Write(p); return err }, nil, nil, func(ctx context.Context, attached attachSession, _ io.Writer, _ func() bool, kind, source, dest string) error {
		v := attached.(nonClosingAttachSession)
		if !v.keepCheckpoint || v.wire != "raw" || v.directoryMode != "tar" || kind != "send" || source != "firmware.bin" || dest != "/tmp/cterm/user-files/firmware.bin" {
			return errors.New("draft lost a selected setting")
		}
		return nil
	})
	d.dispatch([]byte("\x1d3\r"))
	if d.transferDone == nil {
		t.Fatal(out.String())
	}
	if err := <-d.transferDone; err != nil {
		t.Fatal(err)
	} else {
		d.finishTransfer(err)
	}
	if !strings.Contains(out.String(), "checkpoint directories require TAR") || len(f.writtenData()) != 0 {
		t.Fatal(out.String())
	}
}

func TestAttachCheckpointUsesSavedBindingAndRefusesChangedReadOnlyOrNonSerialTargets(t *testing.T) {
	root := isolateShortcutCheckpoints(t)
	original := &checkpointShortcutSession{target: mcpListedSession{ID: "original-id", Reference: "SER-1", Transport: "serial", Endpoint: "COM-FIXTURE", State: "open"}}
	wrapped := nonClosingAttachSession{attachSession: original, keepCheckpoint: true}
	if err := runAttachShortcutFileTransfer(context.Background(), wrapped, checkpointOutputFailure{}, func() bool { return false }, "jobs", "", ""); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("empty listing output failure: %v", err)
	}
	source := filepath.Join(t.TempDir(), "source.bin")
	if err := os.WriteFile(source, []byte("snapshot"), 0600); err != nil {
		t.Fatal(err)
	}
	peer, _, err := fileCheckpointPeer(context.Background(), fileOptions{session: original.target.ID, endpoint: defaultMCPEndpoint}, fileCommandDependencies{listSessions: func(context.Context, string) ([]mcpListedSession, error) {
		return []mcpListedSession{original.target}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := app.CreateTransferCheckpoint(context.Background(), root, "send", source, "/tmp/out", peer, app.CheckpointTarget{Registration: "ABCDEFGHIJKLMNOPQRSTUVWXYZ"}, app.FileTransferWireBase64)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := runAttachShortcutFileTransfer(context.Background(), wrapped, &output, func() bool { return false }, "jobs", "", ""); err != nil || !strings.Contains(output.String(), saved.ID) {
		t.Fatalf("%s %v", output.String(), err)
	}
	if err := runAttachShortcutFileTransfer(context.Background(), wrapped, checkpointOutputFailure{}, func() bool { return false }, "jobs", "", ""); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("listing output failure: %v", err)
	}
	original.calls = 0
	original.change = true
	if err := runAttachShortcutFileTransfer(context.Background(), wrapped, io.Discard, func() bool { return false }, "resume", saved.ID, ""); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatal(err)
	}
	original.change = false
	original.leaseErr = os.ErrPermission
	if err := runAttachShortcutFileTransfer(context.Background(), wrapped, io.Discard, func() bool { return false }, "resume", saved.ID, ""); !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	if len(original.writtenData()) != 0 {
		t.Fatal("rejected resume wrote device bytes")
	}
	original.target.Transport = "ssh"
	if err := runAttachShortcutFileTransfer(context.Background(), wrapped, io.Discard, func() bool { return false }, "jobs", "", ""); err == nil || !strings.Contains(err.Error(), "sftp") {
		t.Fatal(err)
	}
	original.target.Transport = "serial"
	wrapped.directoryMode = "files"
	if err := runAttachShortcutFileTransfer(context.Background(), wrapped, io.Discard, func() bool { return false }, "send", source, "/tmp/out"); err == nil || !strings.Contains(err.Error(), "per-file") {
		t.Fatal(err)
	}
	saved.Phase = "publishing"
	data, _ := json.Marshal(saved)
	if err := os.WriteFile(filepath.Join(root, saved.ID, "checkpoint.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := runAttachShortcutFileTransfer(context.Background(), wrapped, io.Discard, func() bool { return false }, "resume", saved.ID, ""); !errors.Is(err, app.ErrTransferPublicationUncertain) {
		t.Fatal(err)
	}
}

func TestMCPCheckpointTargetKeepsOriginalRegistration(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	attached, err := newMCPAttachSession(context.Background(), host.server.URL, "board")
	if err != nil {
		t.Fatal(err)
	}
	defer attached.Close()
	lease := attached.(fileLeaseSession)
	if err := lease.AcquireFileTransferLease(t.Context()); err != nil {
		t.Fatal(err)
	}
	first := acquiredCheckpointTarget(nonClosingAttachSession{attachSession: attached})
	if first.Registration == "" || first.ChannelID != "" {
		t.Fatalf("acquired MCP target = %+v", first)
	}
	if err := lease.ReleaseFileTransferLease(t.Context()); err != nil || acquiredCheckpointTarget(attached).Registration != "" {
		t.Fatalf("released MCP receipt: %v", err)
	}
	if err := lease.AcquireFileTransferLease(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := first.Check(acquiredCheckpointTarget(attached)); err != nil {
		t.Fatal(err)
	}
	if err := lease.ReleaseFileTransferLease(t.Context()); err != nil {
		t.Fatal(err)
	}
	source := attached.(shortcutCheckpointTarget)
	endpoint, target, err := source.fileTransferTarget(context.Background())
	if err != nil || endpoint != host.server.URL || target.ID != "board" {
		t.Fatalf("%s %+v %v", endpoint, target, err)
	}
	concrete := attached.(*mcpAttachSession)
	concrete.reference = "different-registration"
	if _, _, err := source.fileTransferTarget(context.Background()); !errors.Is(err, ErrAttachedSessionNotFound) {
		t.Fatal(err)
	}
}
