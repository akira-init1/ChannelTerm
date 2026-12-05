package serial

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"golang.org/x/sys/unix"
)

// Two processes can open a UART before either sets terminal exclusivity.
// A fresh alias must lose the device reservation before it can change speed
// or clear the winning descriptor's reservation during cleanup.
func TestSerialAliasOwnershipPrecedesConfiguration(t *testing.T) {
	master, device := fixtureSerialPTY(t)
	defer unix.Close(master)
	fd, err := unix.Open(device, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "ttyS9")
	if err := os.Symlink(device, alias); err != nil {
		t.Fatal(err)
	}
	before, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range []string{alias, device} {
		opened, err := Open(node, &Mode{BaudRate: 9600})
		if err == nil {
			opened.Close()
			t.Fatal("second descriptor acquired device")
		}
		var busy *PortError
		if !errors.As(err, &busy) || busy.Code() != PortBusy {
			t.Fatalf("alias admission: %v", err)
		}
	}
	after, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil || *before != *after {
		t.Fatalf("losing open changed termios: %v", err)
	}
	if err := unix.Flock(fd, unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(alias, &Mode{BaudRate: 9600})
	if err != nil {
		t.Fatal(err)
	}
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
}

// A held PTY remains discoverable through two UART aliases without changing
// termios or opening the device. The fixture never touches a real serial port.
func TestDiscoveryReadsDeviceMetadataOnly(t *testing.T) {
	master, device := fixtureSerialPTY(t)
	defer unix.Close(master)
	fd, err := unix.Open(device, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := unix.IoctlSetInt(fd, unix.TIOCEXCL, 0); err != nil {
		t.Fatal(err)
	}
	before, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	want := []string{filepath.Join(directory, "ttyHS1"), filepath.Join(directory, "ttyS0")}
	for _, name := range want {
		if err := os.Symlink(device, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(directory, "ttyS9"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(directory, "missing"), filepath.Join(directory, "ttyS8")); err != nil {
		t.Fatal(err)
	}
	got, err := listDeviceNodes(directory)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ports=%v, error=%v", got, err)
	}
	after, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil || *before != *after {
		t.Fatalf("discovery changed terminal settings: %v", err)
	}
}

func fixtureSerialPTY(t *testing.T) (int, string) {
	t.Helper()
	master, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetPointerInt(master, unix.TIOCSPTLCK, 0); err != nil {
		unix.Close(master)
		t.Fatal(err)
	}
	number, err := unix.IoctlGetInt(master, unix.TIOCGPTN)
	if err != nil {
		unix.Close(master)
		t.Fatal(err)
	}
	return master, fmt.Sprintf("/dev/pts/%d", number)
}
