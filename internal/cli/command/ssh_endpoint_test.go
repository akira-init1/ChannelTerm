package command

import (
	"context"
	"flag"
	"io"
	"slices"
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
