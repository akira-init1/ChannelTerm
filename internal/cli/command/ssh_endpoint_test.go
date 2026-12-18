package command

import (
	"context"
	"flag"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestSSHMountComparesEscapedSegments(t *testing.T) {
	for _, tc := range []struct {
		request, mount string
		match          bool
	}{
		{"/lab%20one", "/lab one", true},
		{"/lab%2Fone", "/lab/one", false},
		{"/lab%252Fone", "/lab%2Fone", false},
		{"/lab%20one", "/lab+one", false},
		{"/lab", "/lab/", false},
		{"/lab%", "/lab%", false},
	} {
		if sameMCPPath(tc.request, tc.mount) != tc.match {
			t.Errorf("request %q, mount %q: want match=%v", tc.request, tc.mount, tc.match)
		}
	}
}

func TestSSHOptionalEndpoint(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.String("endpoint", "", "")
	fs.String("label", "", "")
	fs.Bool("private", false, "")
	for _, tc := range []struct{ in, want []string }{
		{[]string{"--endpoint", "u@host"}, []string{"--endpoint=" + defaultMCPEndpoint, "u@host"}},
		{[]string{"--endpoint", "--private", "u@host"}, []string{"--endpoint=" + defaultMCPEndpoint, "--private", "u@host"}},
		{[]string{"--endpoint", "37999", "u@host"}, []string{"--endpoint", "37999", "u@host"}},
		{[]string{"--label", "--endpoint", "u@host"}, []string{"--label", "--endpoint", "u@host"}},
	} {
		if got := normalizeSSHEndpointArgs(fs, tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("%q -> %q", tc.in, got)
		}
	}
	u, err := localSSHHostEndpoint("37999")
	if err != nil || u.String() != "http://127.0.0.1:37999/mcp" {
		t.Fatalf("%v %v", u, err)
	}
	if u, err := localSSHHostEndpoint("http://[::1]:37999/lab%20one"); err != nil || u.EscapedPath() != "/lab%20one" {
		t.Fatalf("IPv6 endpoint: %v %v", u, err)
	}
	for _, address := range []string{"localhost:37999", "http://LOCALHOST:37999/mcp"} {
		if u, err := localSSHHostEndpoint(address); err != nil || u.String() != "http://127.0.0.1:37999/mcp" {
			t.Errorf("localhost endpoint %s: %v %v", address, u, err)
		}
	}
	for _, address := range []string{"localhost.example:37999", "http://localhost.example:37999/mcp", "http://user@localhost:37999/mcp", "http://localhost:37999/mcp?x=1"} {
		if _, err := localSSHHostEndpoint(address); err == nil {
			t.Errorf("accepted %s", address)
		}
	}
	for _, bad := range []string{"", "0", "65536", "182.16.13.1", "http://182.16.13.1:37999/mcp", "http://user@127.0.0.1:37999/mcp", "https://127.0.0.1:37999/mcp", "http://127.0.0.1:37999/mcp?q=1"} {
		if _, err := localSSHHostEndpoint(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, args := range [][]string{{"u@host", "--endpoint", "--private"}, {"u@host", "--endpoint", "--listen", "127.0.0.1:0"}} {
		if err := runSSH(context.Background(), args, nil, io.Discard, nil); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
}

func TestHostAddresses(t *testing.T) {
	for input, want := range map[string]string{
		"37999": "http://127.0.0.1:37999/mcp", "127.0.0.1:37999": "http://127.0.0.1:37999/mcp", "[::1]:37999": "http://[::1]:37999/mcp",
		"http://[::1]:37999/lab%20one": "http://[::1]:37999/lab%20one", "https://remote.example/lab": "https://remote.example/lab",
	} {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		address := hostEndpointFlag(fs, "test")
		if err := fs.Parse([]string{"--endpoint", "37099", "--endpoint=" + input}); err != nil || *address != want {
			t.Errorf("%q: %v %s", input, err, *address)
		}
	}
	for _, s := range []string{"", "0", "65536", "127.0.0.1:0", "[::1]:65536", "192.0.2.2:37999", "name:8080", "http://user:fake@127.0.0.1/mcp", "ftp://host/", "http://:9999/mcp", "http://localhost:/mcp", "http://localhost:65536/mcp", "http://localhost:0/mcp"} {
		if _, err := normalizeHostEndpoint(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}
func TestCommandsRejectInvalidHostAddress(t *testing.T) {
	for _, args := range [][]string{
		{"serial", "imx6ull"}, {"ssh", "u@board.example", "-p", "2222"}, {"attach", "SER-1"}, {"list"}, {"events", "SER-1"}, {"file", "send", "fake"}, {"file", "receive", "fake", "out"}, {"diagnostics", "--session", "SER-1", "--output", "dummy.zip"}, {"gdb-list"},
	} {
		err := runWithIO(context.Background(), append(args, "--endpoint", "65536"), strings.NewReader(""), io.Discard, nil)
		if err == nil || !strings.Contains(err.Error(), "endpoint") {
			t.Errorf("%v: %v", args, err)
		}
	}
}
