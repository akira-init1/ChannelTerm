package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
	gossh "golang.org/x/crypto/ssh"
)

// Linux supplies the Bash PTY required by terminal_exec. Other platforms
// exercise the real terminal stream, control proof and file protocol with echo.
func businessTestShell(t *testing.T, dir string) func(gossh.Channel) {
	if runtime.GOOS != "linux" {
		return func(ch gossh.Channel) { _, _ = io.Copy(ch, ch) }
	}
	return func(ch gossh.Channel) {
		cmd := exec.CommandContext(t.Context(), "script", "-qefc", "bash --noprofile --norc -i", "/dev/null")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "HISTFILE=/dev/null", "TERM=dumb", "PS1=fixture> ")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch
		_ = cmd.Run()
	}
}

type businessBearer string

func (b businessBearer) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

type businessAgent struct {
	t       *testing.T
	session *protocol.ClientSession
	channel string
}

func newBusinessAgent(t *testing.T, ctx context.Context, endpoint, token, channel string) *businessAgent {
	t.Helper()
	c := protocol.NewClient(&protocol.Implementation{Name: "business-test", Version: "1"}, nil)
	register := configureControlTestClient(t, c)
	s, err := c.Connect(ctx, &protocol.StreamableClientTransport{Endpoint: endpoint, DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: businessBearer(token)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	register(s)
	return &businessAgent{t, s, channel}
}

func (a *businessAgent) close() { _ = a.session.Close() }

func (a *businessAgent) tool(name string, args map[string]any, allowed bool) map[string]any {
	a.t.Helper()
	r := callTool(a.t, a.session, name, args)
	if r.IsError == allowed {
		a.t.Fatalf("%s: %s", name, resultText(a.t, r))
	}
	if !allowed {
		body, _ := r.StructuredContent.(map[string]any)
		detail, _ := body["error"].(map[string]any)
		if detail["code"] != "permission_denied" {
			a.t.Fatalf("%s failed outside authorization: %s", name, resultText(a.t, r))
		}
		return nil
	}
	return r.StructuredContent.(map[string]any)
}

func (a *businessAgent) transfer(key, protocol, direction string, allowed bool) string {
	a.t.Helper()
	source, destination := "source", "/"+key
	if direction == "receive" {
		source, destination = "/before", key
	}
	r := a.tool("file_transfer", map[string]any{"action": "start", "channel_id": a.channel, "transport": protocol, "request_id": key, "sources": []string{source}, "destination": destination, "direction": direction}, allowed)
	if !allowed {
		return ""
	}
	return r["status"].(map[string]any)["transfer_id"].(string)
}

func (a *businessAgent) status(id string) app.TransferStatus {
	a.t.Helper()
	r := a.tool("file_transfer", map[string]any{"action": "status", "transfer_id": id, "wait_ms": 5000}, true)
	data, err := json.Marshal(r["status"])
	if err != nil {
		a.t.Fatal(err)
	}
	var status app.TransferStatus
	if err := json.Unmarshal(data, &status); err != nil {
		a.t.Fatal(err)
	}
	return status
}

func (a *businessAgent) exercise(phase string) string {
	a.t.Helper()
	row := a.tool("terminal_read", map[string]any{"channel_id": a.channel}, true)
	gen := row["registration_generation"].(string)
	r := a.tool("terminal_control", map[string]any{"action": "status", "channel_id": a.channel}, true)
	version := r["proof"].(map[string]any)["version"]
	a.tool("terminal_control", map[string]any{"action": "begin", "channel_id": a.channel, "version": version}, true)
	a.tool("terminal_write", map[string]any{"channel_id": a.channel, "data": "\n", "actor": "agent"}, true)
	if runtime.GOOS == "linux" {
		cmd := a.tool("terminal_exec", map[string]any{"channel_id": a.channel, "command": "echo " + phase + " >> command-runs && printf fixture-ok", "timeout_ms": 5000}, true)
		if cmd["exit_code"] != float64(0) {
			a.t.Fatal(cmd)
		}
	}
	status := a.status(a.transfer(phase, "sftp", "send", true))
	if status.State != "completed" || status.SHA256 != fmt.Sprintf("%x", sha256.Sum256(fixtureBody)) {
		a.t.Fatal("file verification", status)
	}
	a.transfer(phase+"-deny-scp", "scp", "send", false)
	a.transfer(phase+"-deny-download", "sftp", "receive", false)
	return gen
}

func (a *businessAgent) blockTransfer(key string, peer *filePeer) string {
	a.t.Helper()
	peer.hold.Store(true)
	defer peer.hold.Store(false)
	id := a.transfer(key, "sftp", "send", true)
	select {
	case <-peer.pending:
	case <-time.After(5 * time.Second):
		a.t.Fatal("transfer never reached the SSH peer")
	}
	return id
}

func checkInterruptedBusinessTask(t *testing.T, ctx context.Context, id string) {
	t.Helper()
	records, err := config.DefaultTaskInterruptions()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := records.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ID == id && r.State == "interrupted" && r.DeviceOutcome == "unknown" {
			return
		}
	}
	t.Fatal("missing interrupted/unknown result for original transfer", id)
}
