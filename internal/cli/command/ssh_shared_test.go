package command

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// TestSSHOpensSecondSessionOnForegroundHost exercises both CLI entry paths
// against independent loopback SSH servers and the real authenticated Host.
func TestSSHOpensSecondSessionOnForegroundHost(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	t.Setenv(httpAuthTokenEnvVar, "")
	first, _ := sshCommandServer(t)
	second, _ := sshCommandServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	start := func(address string, args []string) (*lockedBuffer, *io.PipeWriter, <-chan error) {
		in, keys := io.Pipe()
		t.Cleanup(func() { keys.Close(); in.Close() })
		var out lockedBuffer
		done := make(chan error, 1)
		go func() { done <- runSSHAt(ctx, args, in, &out, nil, address) }()
		waitSSHOutput(t, &out, "test-shell$ ")
		return &out, keys, done
	}
	output, owner, ownerDone := start(defaultMCPListen, first)
	_, after, ok := strings.Cut(output.String(), "Shared Host: ")
	if !ok {
		t.Fatal("missing Host address")
	}
	endpoint := strings.Fields(after)[0]
	for i, flag := range second {
		if flag == "--listen" {
			second = append(second[:i], second[i+2:]...)
			break
		}
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(httpAuthTokenEnvVar, "unregistered-fixture-token")
	for _, options := range [][]string{nil, {"--endpoint", endpoint}, {"--shared"}} {
		args := append(append([]string(nil), second...), options...)
		if err := runSSHAt(ctx, args, strings.NewReader(""), io.Discard, nil, u.Host); err == nil || !strings.Contains(err.Error(), "Unauthorized") {
			t.Fatalf("unregistered client %v: %v", options, err)
		}
	}
	t.Setenv(httpAuthTokenEnvVar, "")
	_, attached, attachedDone := start(u.Host, second)
	if _, err := attached.Write([]byte{0x1d, 'q'}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-attachedDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	listed, err := listMCPSessions(ctx, endpoint)
	if err != nil || len(listed) != 2 {
		t.Fatalf("after detach: sessions=%+v err=%v", listed, err)
	}
	for _, s := range listed {
		if s.State != "open" {
			t.Fatalf("Session after detach: %+v", s)
		}
	}
	if _, err := owner.Write([]byte{0x1d, 'q'}); err != nil {
		t.Fatal(err)
	}
	waitSSHOutput(t, output, "close its Sessions? [y/N]")
	if _, err := owner.Write([]byte("y\r")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ownerDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

// TestSharedSSHConfirmsHandshake exercises the streamed challenge and ensures
// a rejected fingerprint never attaches, even if the server sends a result.
func TestSharedSSHConfirmsHandshake(t *testing.T) {
	t.Setenv(httpAuthTokenEnvVar, "fixture-management")
	for _, approve := range []bool{false, true} {
		decision := make(chan bool, 1)
		challenge := strings.Repeat("a", 64)
		host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer fixture-management" {
				t.Error("unexpected method or credential")
			}
			switch r.URL.Path {
			case guiapi.SSHPath:
				w.Header().Set("Content-Type", "application/x-ndjson")
				var req guiapi.SSHRequest
				if json.NewDecoder(r.Body).Decode(&req) != nil || !req.ConfirmHostKey || req.Password == nil || *req.Password != "fixture-password" {
					t.Error("missing shared credentials/confirmation")
				}
				enc := json.NewEncoder(w)
				enc.Encode(map[string]string{"event": "trust", "challenge_id": challenge, "address": "test:22", "algorithm": "ssh-ed25519", "fingerprint": "SHA256:fixture"})
				w.(http.Flusher).Flush()
				select {
				case <-decision:
				case <-r.Context().Done():
					return
				}
				enc.Encode(map[string]string{"event": "result", "session_id": "fixture-session"})
			case guiapi.SSHConfirmPath:
				var answer struct {
					ID     string `json:"challenge_id"`
					Accept bool
				}
				if json.NewDecoder(r.Body).Decode(&answer) != nil || answer.ID != challenge || answer.Accept != approve {
					t.Error("incorrect trust decision")
				}
				decision <- answer.Accept
			default:
				http.NotFound(w, r)
			}
		}))
		u, err := url.Parse(host.URL)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		id, err := createSharedSSH(ctx, u, sshtransport.Config{Password: func(context.Context) ([]byte, error) { return []byte("fixture-password"), nil }, ConfirmHostKey: func(_ context.Context, key sshtransport.HostKey) (bool, error) {
			if key.Fingerprint != "SHA256:fixture" {
				t.Fatal("wrong key")
			}
			return approve, nil
		}}, "", "", false, false)
		cancel()
		host.Close()
		if approve && (err != nil || id != "fixture-session") || !approve && (err == nil || id != "") {
			t.Fatalf("approve=%t id=%q err=%v", approve, id, err)
		}
	}
}

func TestSharedSSHRequiresRequestedResponseProtocol(t *testing.T) {
	t.Setenv(httpAuthTokenEnvVar, "fixture-management")
	const plain = `{"session_id":"fixture-session"}`
	const result = `{"event":"result","session_id":"fixture-session"}` + "\n"
	const failure = `{"error":"authentication_failed"}`
	const streamFailure = `{"event":"error","error":"authentication_failed"}` + "\n"
	for _, test := range []struct {
		name, media, body string
		confirm           bool
		status            int
		wantID, wantError string
	}{
		{"strict success", "application/json; charset=utf-8", plain, false, 200, "fixture-session", ""},
		{"strict setup failure", "application/json", failure, false, 422, "", "SSH authentication failed"},
		{"known key stream", "application/x-ndjson", result, true, 200, "fixture-session", ""},
		{"stream failure", "application/x-ndjson", streamFailure, true, 200, "", "SSH authentication failed"},
		{"unexpected stream", "application/x-ndjson", result, false, 200, "", "invalid shared SSH result"},
		{"unexpected result tag", "application/json", result, false, 200, "", "invalid shared SSH result"},
		{"ambiguous strict result", "application/json", plain + failure, false, 200, "", "invalid shared SSH result"},
		{"strict response limit", "application/json", plain + strings.Repeat(" ", 8192), false, 200, "", "invalid shared SSH result"},
		{"result with failure status", "application/json", plain, false, 422, "", "invalid shared SSH result"},
		{"unexpected plain reply", "application/json", plain, true, 200, "", "invalid shared SSH result"},
		{"ambiguous stream result", "application/x-ndjson", result + streamFailure, true, 200, "", "invalid shared SSH result"},
		{"wrong terminal event", "application/x-ndjson", `{"event":"trust","error":"authentication_failed"}` + "\n", true, 200, "", "invalid shared SSH result"},
		{"stream frame limit", "application/x-ndjson", strings.Repeat(" ", 8192) + result, true, 200, "", "invalid shared SSH result"},
		{"unfinished frame", "application/x-ndjson", strings.TrimSuffix(result, "\n"), true, 200, "", "invalid shared SSH result"},
	} {
		t.Run(test.name, func(t *testing.T) {
			host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != guiapi.SSHPath {
					t.Error("unexpected confirmation request")
				}
				w.Header().Set("Content-Type", test.media)
				w.WriteHeader(test.status)
				io.WriteString(w, test.body)
			}))
			defer host.Close()
			endpoint, err := url.Parse(host.URL)
			if err != nil {
				t.Fatal(err)
			}
			settings := sshtransport.Config{PrivateKeyPath: "fixture-key"}
			if test.confirm {
				settings.ConfirmHostKey = func(context.Context, sshtransport.HostKey) (bool, error) {
					t.Error("unexpected trust prompt")
					return false, nil
				}
			}
			id, err := createSharedSSH(context.Background(), endpoint, settings, "", "", false, false)
			if id != test.wantID || test.wantError == "" && err != nil || test.wantError != "" && (err == nil || !strings.Contains(err.Error(), test.wantError)) {
				t.Fatalf("id=%q err=%v", id, err)
			}
		})
	}
}
