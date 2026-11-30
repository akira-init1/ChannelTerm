package config

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestTransferInterruptionAcrossOwnerProcessExit(t *testing.T) {
	const id = "FT-AAAAAAAAAAAAAAAAAAAAAAAAAA"
	const childDir = "CHANNELTERM_TEST_INTERRUPTION_OWNER"
	if dir := os.Getenv(childDir); dir != "" {
		s := TransferInterruptions{Directory: dir}
		finish, err := s.Begin(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = finish(context.Background()) }()
		fmt.Println("recorded")
		var single [1]byte
		if _, err := os.Stdin.Read(single[:]); err != nil {
			t.Fatal(err)
		}
		os.Exit(23) // Abrupt owner exit deliberately skips worker cleanup.
	}
	s := TransferInterruptions{Directory: filepath.Join(t.TempDir(), "records")}
	if rows, err := s.List(t.Context()); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if _, err := os.Stat(s.Directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("empty list created storage", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTransferInterruptionAcrossOwnerProcessExit$")
	child.Env = append(os.Environ(), childDir+"="+s.Directory)
	child.Stderr = os.Stderr
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	in, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewScanner(out)
	if !reader.Scan() || reader.Text() != "recorded" {
		t.Fatal("child did not publish its record", reader.Err())
	}
	if rows, err := s.List(ctx); err != nil || len(rows) != 0 {
		t.Fatal("live owner misclassified", rows, err)
	}
	if err := s.Acknowledge(ctx, id); err == nil {
		t.Fatal("removed an active record")
	}
	if _, err := in.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	var exited *exec.ExitError
	if err := child.Wait(); !errors.As(err, &exited) || exited.ExitCode() != 23 {
		t.Fatal("unexpected child exit", err)
	}
	want := []InterruptedTransfer{{ID: id, State: "interrupted", DeviceOutcome: "unknown"}}
	for range 2 {
		rows, err := s.List(ctx)
		if err != nil || !reflect.DeepEqual(rows, want) {
			t.Fatal(rows, err)
		}
	}
	if _, err := s.Begin(ctx, id); err == nil {
		t.Fatal("overwrote interruption")
	}
	if err := s.Acknowledge(ctx, id); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.List(ctx); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestTransferInterruptionPreservesUnrecognizedData(t *testing.T) {
	s := TransferInterruptions{Directory: t.TempDir()}
	const id = "FT-BBBBBBBBBBBBBBBBBBBBBBBBBB"
	path := filepath.Join(s.Directory, id+".pending")
	if err := os.WriteFile(path, []byte("operator data"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Begin(t.Context(), id); err == nil {
		t.Fatal("overwrote file")
	}
	if err := s.Acknowledge(t.Context(), id); err == nil {
		t.Fatal("accepted unexpected contents")
	}
	if err := s.Acknowledge(t.Context(), "../other"); err == nil {
		t.Fatal("accepted relative path")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "operator data" {
		t.Fatal("lost original data", err)
	}
}

func TestFinishingTransferPreservesChangedMarker(t *testing.T) {
	s := TransferInterruptions{Directory: t.TempDir()}
	const id = "FT-CCCCCCCCCCCCCCCCCCCCCCCCCC"
	finish, err := s.Begin(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Directory, id+".pending")
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Leave the byte covered by Windows' advisory owner lock alone.
	_, writeErr := f.WriteAt([]byte("user"), 8)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		t.Fatal(err)
	}
	if err := finish(t.Context()); err == nil {
		t.Fatal("deleted changed marker")
	}
	if data, err := os.ReadFile(path); err != nil || len(data) != 12 || string(data[8:]) != "user" {
		t.Fatal("operator data lost", err)
	}
}
