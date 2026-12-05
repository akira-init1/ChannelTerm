package config

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// A fresh test process owns each flock. Both edits refer to the same reviewed
// contents, so exactly one may commit regardless of OS scheduling.
func TestProfileWriteAcrossProcesses(t *testing.T) {
	if path := os.Getenv("CHANNELTERM_TEST_PROFILE_PATH"); path != "" {
		store := SerialStore(path)
		_, err := store.Update(t.Context(), os.Getenv("CHANNELTERM_TEST_PROFILE_REV"), os.Getenv("CHANNELTERM_TEST_PROFILE_ID"), func(p *SerialConnection) error {
			if os.Getenv("CHANNELTERM_TEST_PROFILE_EXIT") == "1" {
				os.Exit(24)
			}
			p.Port = "new-" + os.Getenv("CHANNELTERM_TEST_PROFILE_WRITER")
			return nil
		})
		if errors.Is(err, ErrRevisionConflict) {
			os.Exit(23)
		}
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	store := SerialStore(path)
	snapshot, err := store.Create(t.Context(), "missing", SerialConnection{ProfileHeader: ProfileHeader{Name: "fixture"}, Port: "original"}, true)
	if err != nil {
		t.Fatal(err)
	}
	child := func(name, crash string) *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestProfileWriteAcrossProcesses$")
		cmd.Env = append(os.Environ(), "CHANNELTERM_TEST_PROFILE_PATH="+path, "CHANNELTERM_TEST_PROFILE_REV="+snapshot.Revision, "CHANNELTERM_TEST_PROFILE_ID="+snapshot.DefaultID, "CHANNELTERM_TEST_PROFILE_WRITER="+name, "CHANNELTERM_TEST_PROFILE_EXIT="+crash)
		return cmd
	}
	original, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	interrupted := child("aborted", "1")
	if out, err := interrupted.CombinedOutput(); err == nil || interrupted.ProcessState.ExitCode() != 24 {
		t.Fatalf("interrupted writer: %v %s", err, out)
	}
	got, err := os.ReadFile(store.path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatal("process death altered committed snapshot", err)
	}
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for _, name := range []string{"left", "right"} {
		wg.Go(func() {
			cmd := child(name, "0")
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil {
				t.Errorf("start writer: %v", err)
				return
			}
			code := cmd.ProcessState.ExitCode()
			if code != 0 && code != 23 {
				t.Errorf("writer: %v %s", err, out)
			}
			codes <- code
		})
	}
	wg.Wait()
	close(codes)
	var commits, conflicts int
	for code := range codes {
		if code == 0 {
			commits++
		} else if code == 23 {
			conflicts++
		}
	}
	saved, err := store.List()
	if err != nil || commits != 1 || conflicts != 1 || len(saved.Connections) != 1 || saved.Connections[0].Port == "original" {
		t.Fatal(saved, commits, conflicts, err)
	}
}

func TestExternalEditDuringProfileTransaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	store := SerialStore(path)
	before, err := store.Create(t.Context(), "missing", SerialConnection{ProfileHeader: ProfileHeader{Name: "one"}, Port: "port"}, true)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	external := append(data, []byte("\n# edited outside ChannelTerm\n")...)
	_, err = store.Update(t.Context(), before.Revision, before.DefaultID, func(p *SerialConnection) error { p.Name = "lost"; return os.WriteFile(store.path, external, 0600) })
	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(store.path)
	if err != nil || !bytes.Equal(actual, external) {
		t.Fatal("external edit lost", err)
	}
}
