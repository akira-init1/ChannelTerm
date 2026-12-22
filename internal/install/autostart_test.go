package install

import (
	"context"
	"errors"
	"os"
	"testing"
)

func TestAutostartCleanupBeforeRemovingCommands(t *testing.T) {
	m, _ := newTestManager(t, "1.0.0", "test")
	calls := 0
	denied := true
	m.startup = func(ctx context.Context, binary, action string, boot bool) (bool, error) {
		if action != "disable" || binary != m.layout.binaryPath {
			t.Fatal(binary, action)
		}
		if _, err := os.Stat(binary); err != nil {
			t.Fatal(err)
		}
		if denied {
			return false, errors.New("simulated access denied")
		}
		if boot != (calls == 0) {
			t.Fatal("unexpected mode")
		}
		calls++
		return false, nil
	}
	if _, err := m.Autostart(context.Background(), "invalid", false); err == nil {
		t.Fatal("unexpected operation")
	}
	if _, err := m.Install(InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Uninstall(UninstallOptions{}); err == nil {
		t.Fatal("ignored cleanup failure")
	}
	denied = false
	if _, err := m.Uninstall(UninstallOptions{}); err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
}
