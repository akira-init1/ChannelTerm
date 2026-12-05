package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/gofrs/flock"
)

func TestSerialProfilesShareConfigurationWithoutOpeningHardware(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	manager := session.NewManager()
	defer manager.Close()
	application, err := New(Dependencies{Manager: manager, Serial: SerialDependencies{ConfigPath: func() (string, error) { return path, nil }}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	snapshot, err := application.ReadSerialProfiles(ctx)
	if err != nil || len(snapshot.Profiles) != 0 {
		t.Fatalf("empty read: %+v %v", snapshot, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read created configuration")
	}
	file, err := config.ReadSerialSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := file.Resolve("", config.SerialOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	revision := func() string {
		t.Helper()
		s, err := application.ReadSerialProfiles(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s.Revision
	}
	profile.Port = "FAKE-NOT-OPENED"
	profile.Wake = true
	if err := application.SaveSerialProfile(ctx, "first", profile, false, revision()); err != nil {
		t.Fatal(err)
	}
	if err := application.SaveSerialProfile(ctx, "first", profile, false, revision()); !errors.Is(err, ErrSerialProfileExists) {
		t.Fatalf("overwrite: %v", err)
	}
	var wg sync.WaitGroup
	for _, name := range []string{"second", "third"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				err := application.SaveSerialProfile(ctx, name, profile, false, revision())
				if errors.Is(err, config.ErrRevisionConflict) {
					continue
				}
				if err != nil {
					t.Error(err)
				}
				break
			}
		}()
	}
	wg.Wait()
	if err := application.SetSerialDefault(ctx, "missing", revision()); !errors.Is(err, config.ErrProfileNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if err := application.SetSerialDefault(ctx, "second", revision()); err != nil {
		t.Fatal(err)
	}
	profile.BaudRate = 9600
	if err := application.SaveSerialProfile(ctx, "first", profile, true, revision()); err != nil {
		t.Fatal(err)
	}
	snapshot, err = application.ReadSerialProfiles(ctx)
	if err != nil || snapshot.Default != "second" || len(snapshot.Profiles) != 3 || snapshot.Profiles[0].Profile.BaudRate != 9600 {
		t.Fatalf("snapshot: %+v %v", snapshot, err)
	}
	// The existing CLI reader and resolver see the same persisted fields/default.
	cli, err := application.ListSerialProfiles(ctx, path)
	if err != nil || len(cli) != 3 || !cli[0].Profile.Wake {
		t.Fatalf("CLI: %+v %v", cli, err)
	}
	lock := flock.New(filepath.Join(filepath.Dir(path), "connections", "serial.toml.lock"))
	if err := lock.Lock(); err != nil {
		t.Fatal(err)
	}
	defer lock.Unlock()
	cancelled, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := application.SetSerialDefault(cancelled, "first", revision()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lock cancellation: %v", err)
	}
	snapshot, err = application.ReadSerialProfiles(ctx)
	if err != nil || snapshot.Default != "second" {
		t.Fatalf("cancel changed default: %+v %v", snapshot, err)
	}
	profile.BaudRate = -1
	if err := application.SaveSerialProfile(ctx, "bad", profile, false, revision()); err == nil {
		t.Fatal("invalid settings saved")
	}
}
