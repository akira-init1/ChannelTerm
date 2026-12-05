package command

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// The temporary child writes exactly one byte on its private stdout after bind.
const attachmentHostBound byte = 1

type attachmentHostAck chan struct{}

func (ack attachmentHostAck) Write(p []byte) (int, error) {
	if len(p) == 1 && p[0] == attachmentHostBound {
		ack <- struct{}{}
	}
	return len(p), nil
}

// Keep the tail, including the final error printed by main, even if the
// lifecycle journal falls back to stderr for the lifetime of this process.
type hostStderr []byte

func (tail *hostStderr) Write(p []byte) (int, error) {
	const limit = 4096
	n := len(p)
	if n >= limit {
		*tail = append((*tail)[:0], p[n-limit:]...)
	} else {
		keep := min(len(*tail), limit-n)
		copy(*tail, (*tail)[len(*tail)-keep:])
		*tail = append((*tail)[:keep], p...)
	}
	return n, nil
}

// ensureMCPHost returns an authenticated client and, only to the attachment
// whose child bound the default listener, that child's shutdown handle.
func ensureMCPHost(ctx context.Context, endpoint string) (*instanceMCPClient, *autoStartedMCPHost, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if endpoint != defaultMCPEndpoint {
		client, _, err := connectMCPClient(ctx, endpoint)
		return client, nil, err
	}
	return connectOrStartLocalHost(ctx, defaultMCPListen, func() *exec.Cmd {
		command := exec.Command(os.Args[0], "mcp", "--transport", "http")
		command.Env = append(os.Environ(), internalTemporaryHostEnvVar+"=1")
		return command
	})
}

func connectOrStartLocalHost(ctx context.Context, address string, childCommand func() *exec.Cmd) (*instanceMCPClient, *autoStartedMCPHost, error) {
	return connectAfterHostProbe(ctx, address, probeHostListener(ctx, address), childCommand)
}

func probeHostListener(ctx context.Context, address string) error {
	socket, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err == nil {
		_ = socket.Close()
	}
	return err
}

func hostListenerRefused(err error) bool {
	// Winsock uses WSAECONNREFUSED rather than Go's synthetic Windows errno.
	return errors.Is(err, syscall.ECONNREFUSED) || runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(10061))
}

// Only the initial TCP probe can authorize startup. Once it succeeds, return
// the MCP handshake result even if the listener disappears between connections.
func connectAfterHostProbe(ctx context.Context, address string, probeErr error, childCommand func() *exec.Cmd) (*instanceMCPClient, *autoStartedMCPHost, error) {
	endpoint := httpEndpoint(address, defaultMCPPath)
	if probeErr == nil {
		client, _, err := connectMCPClient(ctx, endpoint)
		return client, nil, err
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if !hostListenerRefused(probeErr) {
		return nil, nil, fmt.Errorf("probe Session Host %q: %w", endpoint, probeErr)
	}
	command := childCommand()
	ack := make(attachmentHostAck, 1)
	var stderr hostStderr
	command.Stdout, command.Stderr = ack, &stderr
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := command.Start(); err != nil {
		return nil, nil, fmt.Errorf("start Session Host: %w", err)
	}
	done := make(chan struct{})
	host := &autoStartedMCPHost{
		done:   done,
		signal: func() error { return command.Process.Signal(os.Interrupt) },
		kill:   command.Process.Kill,
	}
	var waitErr error
	go func() {
		waitErr = command.Wait()
		close(done)
	}()
	var exited bool
	select {
	case <-ctx.Done():
		host.stop()
		return nil, nil, fmt.Errorf("wait for Session Host %q: %w", endpoint, ctx.Err())
	case <-done:
		// Another process can acquire the port after refusal. Authenticate
		// the current listener before reusing it, without claiming ownership.
		exited = true
	case <-ack:
	}
	client, _, err := connectMCPClient(ctx, endpoint)
	if err != nil {
		if exited {
			detail := strings.TrimSpace(string(stderr))
			return nil, nil, errors.Join(fmt.Errorf("Session Host exited during startup: %s", detail), waitErr, err)
		}
		host.stop()
		return nil, nil, err
	}
	select {
	case <-done:
		return client, nil, nil
	default:
		return client, host, nil
	}
}
