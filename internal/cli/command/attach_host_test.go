package command

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func unusedAttachAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func TestAttachHostConcurrentBindAndReuse(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	t.Setenv(httpAuthTokenEnvVar, "")
	address := unusedAttachAddress(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	arrived := make(chan struct{}, 2)
	start := make(chan struct{})
	type result struct {
		client *instanceMCPClient
		owned  *autoStartedMCPHost
		err    error
	}
	results := make(chan result, 2)
	for range 2 {
		cmd := attachmentHostCommand(t, address)
		go func() {
			client, host, err := connectOrStartLocalHost(ctx, address, func() *exec.Cmd {
				arrived <- struct{}{}
				select {
				case <-start:
				case <-ctx.Done():
				}
				return cmd
			})
			results <- result{client, host, err}
		}()
	}
	// Both clients observe refusal before either child can bind.
	for range 2 {
		select {
		case <-arrived:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	close(start)
	owners := 0
	for range 2 {
		got := <-results
		if got.owned != nil {
			defer got.owned.stop()
			owners++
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
	address := unusedAttachAddress(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	_, owner, err := connectOrStartLocalHost(ctx, address, func() *exec.Cmd {
		// A non-Host wins the exact port between the probe and the child bind.
		listener, err := net.Listen("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })}
		go server.Serve(listener)
		t.Cleanup(func() { _ = server.Close() })
		return attachmentHostCommand(t, address)
	})
	if owner != nil || err == nil {
		t.Fatalf("owner=%v, err=%v", owner, err)
	}
	for _, want := range []string{"listen for MCP Streamable HTTP", address, "Unauthorized"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	journal, err := os.Open(filepath.Join(directory, "diagnostics", "host-lifecycle.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	events := json.NewDecoder(journal)
	for {
		var record lifecycleRecord
		if err := events.Decode(&record); err != nil {
			t.Fatalf("no recorded bind error: %v", err)
		}
		if record.Event == "host_service_error" && record.Reason == "listen_failed" {
			if record.Errno == 0 {
				t.Fatal("bind failure omitted the OS error")
			}
			break
		}
	}
}
