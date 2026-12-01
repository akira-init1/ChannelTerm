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
	if path := os.Getenv(childPath); path != "" {
		owner, err := (ChannelCatalog{Path: path}).ClaimExecution(first, "ssh", "verified-peer")
		if err != nil {
			t.Fatal(err)
		}
		defer owner()
		fmt.Fprintln(os.Stdout, "claimed")
		var signal [1]byte
		if _, err := os.Stdin.Read(signal[:]); err != nil {
			t.Fatal(err)
		}
		os.Exit(23) // Deliberately bypass normal release.
	}
	catalog := ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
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
	for _, target := range []struct{ id, peer string }{{first, "verified-peer"}, {first, "other-peer"}, {second, "verified-peer"}} {
		if release, err := catalog.ClaimExecution(target.id, "ssh", target.peer); !errors.Is(err, ErrChannelOwned) {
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
}
