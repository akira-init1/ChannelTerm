package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAttachHostPreservesProbeFailure(t *testing.T) {
	t.Setenv(httpAuthTokenEnvVar, "test-credential")
	for _, tc := range []struct {
		name string
		code int
		want string
	}{
		{"unauthorized", http.StatusUnauthorized, "Unauthorized"},
		{"incompatible-protocol", http.StatusOK, "incompatible Host"},
		{"timeout", 0, "deadline exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peer := protocol.NewServer(&protocol.Implementation{Name: "incompatible", Version: "test"}, &protocol.ServerOptions{Capabilities: &protocol.ServerCapabilities{Tools: &protocol.ToolCapabilities{}}})
			incompatible := protocol.NewStreamableHTTPHandler(func(*http.Request) *protocol.Server { return peer }, &protocol.StreamableHTTPOptions{Stateless: true})
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.code == http.StatusOK {
					incompatible.ServeHTTP(w, r)
					return
				}
				if tc.code == 0 {
					select {
					case <-release:
					case <-r.Context().Done():
					}
					return
				}
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(tc.code)
				_, _ = io.WriteString(w, "not an MCP response")
			}))
			defer server.Close()
			defer close(release)
			for _, custom := range []bool{false, true} {
				ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
				var err error
				if custom {
					_, _, err = ensureMCPHost(ctx, server.URL)
				} else {
					_, _, err = connectOrStartLocalHost(ctx, server.Listener.Addr().String(), func() *exec.Cmd {
						t.Fatal("attempted to start an extra Host")
						return nil
					})
				}
				cancel()
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("custom=%v: error = %v, want original %q diagnostic", custom, err, tc.want)
				}
			}
		})
	}
}

// Run the production HTTP Host on the test-selected listener in a disposable
// process. Its stdout is reserved for the parent's bind acknowledgement.
func TestAttachmentHostChild(t *testing.T) {
	address := os.Getenv("CHANNELTERM_TEST_ATTACH_HOST_ADDRESS")
	if address == "" {
		return
	}
	if err := runMCP(t.Context(), []string{"--transport", "http", "--listen", address}, io.Discard); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func attachmentHostCommand(t *testing.T, address string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestAttachmentHostChild$")
	cmd.Env = append(os.Environ(), internalTemporaryHostEnvVar+"=1", "CHANNELTERM_TEST_ATTACH_HOST_ADDRESS="+address)
	return cmd
}

func TestAttachHostProbeTimeoutDoesNotStartChild(t *testing.T) {
	probeErr := &net.OpError{Op: "dial", Net: "tcp", Err: context.DeadlineExceeded}
	client, owner, err := connectAfterHostProbe(t.Context(), "127.0.0.1:0", probeErr, func() *exec.Cmd {
		t.Fatal("attempted to start after a probe timeout")
		return nil
	})
	if client != nil || owner != nil || !errors.Is(err, probeErr) {
		t.Fatalf("client=%v, owner=%v, err=%v, want original probe error", client, owner, err)
	}
}

// Match the wrapped native error from a refused TCP dial on the test OS.
func refusedAttachProbe() error {
	errno := syscall.ECONNREFUSED
	if runtime.GOOS == "windows" {
		errno = syscall.Errno(10061) // WSAECONNREFUSED
	}
	return &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", errno)}
}

func TestAttachHostConcurrentBindAndReuse(t *testing.T) {
	directory := t.TempDir()
	t.Setenv(config.HostConfigDirectoryEnv, directory)
	t.Setenv(httpAuthTokenEnvVar, "")
	reservation, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reservation.Close() })
	address := reservation.Addr().String()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	arrived := make(chan struct{}, 2)
	start := make(chan struct{})
	type result struct {
		client *instanceMCPClient
		owned  *autoStartedMCPHost
		err    error
		child  *exec.Cmd
	}
	results := make(chan result, 2)
	for range 2 {
		cmd := attachmentHostCommand(t, address)
		go func() {
			client, host, err := connectAfterHostProbe(ctx, address, refusedAttachProbe(), func() *exec.Cmd {
				arrived <- struct{}{}
				select {
				case <-start:
				case <-ctx.Done():
				}
				return cmd
			})
			results <- result{client, host, err, cmd}
		}()
	}
	// Both clients have the same refusal. Release the port only when both
	// children are ready to compete for it.
	for range 2 {
		select {
		case <-arrived:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if err := reservation.Close(); err != nil {
		t.Fatal(err)
	}
	close(start)
	owners := 0
	var ownerChild *exec.Cmd
	for range 2 {
		got := <-results
		if got.owned != nil {
			defer got.owned.stop()
			owners++
			ownerChild = got.child
		}
		if got.client != nil {
			_ = got.client.Close()
		}
		if got.err != nil {
			t.Errorf("concurrent startup: %v", got.err)
		}
	}
	if owners != 1 {
		t.Fatalf("owned Host handles = %d, want one", owners)
	}
	listening := attachHostEvent(t, directory, "host_started", "listening")
	if ownerChild.Process == nil || ownerChild.Process.Pid != listening.PID {
		t.Fatalf("owner's child = %v, listening PID = %d", ownerChild.Process, listening.PID)
	}
	client, owner, err := connectOrStartLocalHost(ctx, address, func() *exec.Cmd {
		t.Fatal("attempted to start a third Host")
		return nil
	})
	if err != nil || owner != nil {
		t.Fatalf("reuse: owner=%v, err=%v", owner, err)
	}
	defer client.Close()
	if err := callMCPTool(ctx, client, "terminal_list_sessions", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAttachHostBindFailureRetainsBothDiagnostics(t *testing.T) {
	directory := t.TempDir()
	t.Setenv(config.HostConfigDirectoryEnv, directory)
	t.Setenv(httpAuthTokenEnvVar, "")
	// Keep the winning listener bound throughout. A recently released
	// ephemeral port need not yield a refused TCP probe on a mirrored network.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	address := server.Listener.Addr().String()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	client, owner, err := connectAfterHostProbe(ctx, address, refusedAttachProbe(), func() *exec.Cmd {
		return attachmentHostCommand(t, address)
	})
	var exitErr *exec.ExitError
	if client != nil || owner != nil || !errors.As(err, &exitErr) {
		t.Fatalf("client=%v, owner=%v, err=%v, want the child's exit error", client, owner, err)
	}
	for _, want := range []string{"listen for MCP Streamable HTTP", address, "Unauthorized"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	failure := attachHostEvent(t, directory, "host_service_error", "listen_failed")
	if failure.PID != exitErr.Pid() || failure.Errno == 0 {
		t.Fatalf("bind failure PID=%d errno=%d, want child PID=%d and a native error", failure.PID, failure.Errno, exitErr.Pid())
	}
}

func attachHostEvent(t *testing.T, directory, event, reason string) lifecycleRecord {
	t.Helper()
	journal, err := os.Open(filepath.Join(directory, "diagnostics", "host-lifecycle.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	events := json.NewDecoder(journal)
	for {
		var record lifecycleRecord
		if err := events.Decode(&record); err != nil {
			t.Fatalf("reading journal for %s/%s: %v", event, reason, err)
		}
		if record.Event == event && record.Reason == reason {
			return record
		}
	}
}
