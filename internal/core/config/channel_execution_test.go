package config

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChannelExecutionAcrossProcesses(t *testing.T) {
	const childPath = "CHANNELTERM_TEST_EXECUTION_CATALOG"
	first := "CH-" + strings.Repeat("1", 32)
	second := "CH-" + strings.Repeat("2", 32)
	path := os.Getenv(childPath)
	childMode := path != ""
	if !childMode {
		path = filepath.Join(t.TempDir(), "channels.json")
	}
	// Independent test runs may share the same machine-wide reservation namespace.
	peer, address := "fixture-key:"+path, "fixture-address:"+path
	if childMode {
		owner, err := (ChannelCatalog{Path: path}).ClaimExecution(first, "ssh", "verified-peer")
		if err != nil {
			t.Fatal(err)
		}
		defer owner()
		var sshOwner SSHExecutionOwner
		release, err := sshOwner.Acquire(peer, address)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		fmt.Fprintln(os.Stdout, "claimed")
		var signal [1]byte
		if _, err := os.Stdin.Read(signal[:]); err != nil {
			t.Fatal(err)
		}
		os.Exit(23) // Deliberately bypass normal release.
	}
	catalog := ChannelCatalog{Path: path}
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("LOCALAPPDATA", cache)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestChannelExecutionAcrossProcesses$")
	child.Env = append(os.Environ(), childPath+"="+catalog.Path)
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
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || strings.TrimSpace(line) != "claimed" {
		t.Fatalf("child: %q %v", line, err)
	}
	for _, target := range []struct{ id, backend, peer string }{
		{first, "ssh", "verified-peer"},
		{first, "ssh", "other-peer"},
		{second, "ssh", "verified-peer"},
		{first, "serial", "other-interface"},
	} {
		if release, err := catalog.ClaimExecution(target.id, target.backend, target.peer); !errors.Is(err, ErrChannelOwned) {
			if release != nil {
				_ = release()
			}
			t.Fatal("live owner did not exclude conflicting target", target, err)
		}
	}
	unrelated, err := catalog.ClaimExecution(second, "ssh", "other-peer")
	if err != nil {
		t.Fatal(err)
	}
	defer unrelated()
	// Backend identity namespaces are independent even if their labels coincide.
	// Keep the serial claim live through SSH owner exit and successor acquisition.
	serialID := "CH-" + strings.Repeat("3", 32)
	serialRelease, err := catalog.ClaimExecution(serialID, "serial", "verified-peer")
	if err != nil {
		t.Fatal("independent serial interface blocked by the SSH owner", err)
	}
	defer serialRelease()
	// Host configuration is independent of the OS user's physical ownership namespace.
	t.Setenv(HostConfigDirectoryEnv, t.TempDir())
	otherCache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", otherCache)
	t.Setenv("LOCALAPPDATA", otherCache)
	var sshOwner SSHExecutionOwner
	for _, target := range []struct{ key, address string }{
		{peer, address + "-other"}, {peer + "-other", address},
	} {
		if release, err := sshOwner.Acquire(target.key, target.address); !errors.Is(err, ErrChannelOwned) {
			if release != nil {
				_ = release()
			}
			t.Fatalf("SSH peer alias admitted: %v", err)
		}
	}
	otherRelease, err := sshOwner.Acquire(peer+"-other", address+"-other")
	if err != nil {
		t.Fatal("partial reservation blocked independent SSH peer", err)
	}
	defer otherRelease()
	if _, err := in.Write([]byte{'!'}); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := child.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatal("child did not exit as intended", err)
	}
	release, err := catalog.ClaimExecution(first, "ssh", "verified-peer")
	if err != nil {
		t.Fatal("successor could not acquire after owner exit", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	aliasID := "CH-" + strings.Repeat("4", 32)
	if extra, err := catalog.ClaimExecution(aliasID, "serial", "verified-peer"); !errors.Is(err, ErrChannelOwned) {
		if extra != nil {
			_ = extra()
		}
		t.Fatal("SSH takeover disturbed the independent serial claim", err)
	}
	release, err = sshOwner.Acquire(peer, address)
	if err != nil {
		t.Fatal("SSH peer unavailable after process exit", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}
