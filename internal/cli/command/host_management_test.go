package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestHostSelection(t *testing.T) {
	a := hostView{Record: newHostRecord(defaultMCPListen, "/mcp"), Sessions: []hostSession{{ID: "a", Metadata: session.SessionMetadata{Reference: "SSH-1", Endpoint: "test@a:22"}}}}
	b := hostView{Record: newHostRecord("127.0.0.1:37999", "/lab"), Sessions: []hostSession{{ID: "b", Metadata: session.SessionMetadata{Reference: "SSH-1", Endpoint: "test@b:22"}}}}
	both := []hostView{a, b}
	for _, tc := range []struct {
		views      []hostView
		target     string
		explicit   bool
		incomplete error
		answers    []string
		want       string
	}{
		{nil, "", false, nil, nil, ""},
		{both, "SSH-1", false, nil, nil, ""}, {both, "a", false, nil, nil, ""},
		{both, "SSH-1", false, nil, []string{"q"}, ""}, {both, "SSH-1", false, nil, []string{"3"}, ""},
		{both, "SSH-1", false, nil, []string{"2"}, b.Record.Instance},
		{both, "b", false, nil, []string{"1"}, b.Record.Instance},
		{both, "", false, nil, []string{"2", ""}, ""}, {both, "", false, nil, []string{"2", "y"}, b.Record.Instance},
		{both[:1], "", false, nil, nil, a.Record.Instance}, {both[:1], "", false, errors.New("timeout"), nil, ""},
		{both[1:], "", false, nil, nil, ""}, {both[1:], "", false, nil, []string{"y"}, b.Record.Instance},
		{both[1:], "b", true, nil, nil, b.Record.Instance},
	} {
		var prompt hostPrompt
		if len(tc.answers) > 0 {
			prompt = func(string) (string, error) {
				if len(tc.answers) == 0 {
					t.Fatal("unexpected prompt")
				}
				s := tc.answers[0]
				tc.answers = tc.answers[1:]
				return s, nil
			}
		}
		var out bytes.Buffer
		got, err := selectHost(tc.views, tc.target, tc.explicit, tc.incomplete, &out, prompt)
		if got.Record.Instance != tc.want || (err != nil) != (tc.want == "") || len(tc.answers) > 0 {
			t.Errorf("selection %+v: %v %s", tc, err, out.String())
		}
		if tc.target == "b" && strings.Contains(out.String(), "test@a") {
			t.Fatal("displayed unrelated session")
		}
	}
}

func TestLocalHostRecordOwnership(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(key, dir)
	}
	r := newHostRecord("[::1]:37999", "/lab")
	cleanup, err := publishHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	root, err := hostDirectory()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, r.Instance+".json")
	other := r
	other.PID++
	removeHostRecord(path, other)
	if got, err := readHostRecord(path); err != nil || got != r {
		t.Fatalf("record: %+v %v", got, err)
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("record not cleaned")
	}
	for _, addr := range []string{"192.0.2.1:37999", "0.0.0.0:37099", "user@127.0.0.1:37099", "127.0.0.1:0"} {
		if newHostRecord(addr, "/mcp").valid() {
			t.Errorf("accepted %q", addr)
		}
	}
}

func TestHostRejectsStaleControlRequests(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	r := newHostRecord(defaultMCPListen, "/lab")
	old := snapshotHost(r, application)
	other := snapshotHost(newHostRecord(defaultMCPListen, "/lab"), application)
	stale := old
	stale.Sessions = []hostSession{{ID: "old", Metadata: session.SessionMetadata{Reference: "SSH-1"}}}
	for _, req := range []sshSetupMessage{
		{Kind: "host-stop", MCPPath: "/mcp", View: &old}, {Kind: "host-stop", MCPPath: "/lab", View: &other},
		{Kind: "host-stop", MCPPath: "/lab", View: &stale}, {Kind: "host-close", MCPPath: "/lab", SessionID: "old", View: &stale},
		{Kind: "stop", MCPPath: "/lab", View: &old},
	} {
		if reply := manageHostRequest(application, r, req); reply.Kind != "error" {
			t.Fatalf("accepted %+v", req)
		}
	}
	if res := manageHostRequest(application, r, sshSetupMessage{Kind: "host-stop", MCPPath: "/lab", View: &old}); res.Kind != "ok" {
		t.Fatal(res.Error)
	}
}

func TestManagementOptions(t *testing.T) {
	for _, args := range [][]string{{"close"}, {"close", "SSH-1", "--endpoint", "http://192.0.2.1:37999/mcp"}, {"mcp", "--endpoint", "37999"}, {"mcp", "--stop", "--listen", "127.0.0.1:0"}, {"mcp", "--stop", "--endpoint", "37999", "--path", "/lab"}} {
		if err := runWithIO(context.Background(), args, strings.NewReader(""), io.Discard, nil); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
}

func TestHostDiscoveryRecognizesRefusedLoopback(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(key, dir)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := httpEndpoint(listener.Addr().String(), defaultMCPPath)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = inspectHost(context.Background(), endpoint)
	if !hostConnectionRefused(err) {
		t.Fatalf("closed listener must be recognized as absent, got %v", err)
	}
	for _, other := range []error{context.DeadlineExceeded, os.ErrPermission, net.ErrClosed, context.Canceled} {
		if hostConnectionRefused(other) {
			t.Errorf("unsafe removal after %v", other)
		}
	}
}
