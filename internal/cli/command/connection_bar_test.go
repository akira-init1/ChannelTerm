package command

import (
	"bytes"
	"context"
	"io"
	"testing"
)

func TestRedirectedConnectionDisplay(t *testing.T) {
	var out bytes.Buffer
	writer, stop, err := startConnectionDisplay(context.Background(), &out, func() connectionInfo {
		t.Fatal("redirected output requested display metadata")
		return connectionInfo{}
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(writer, "remote\r\n"); err != nil {
		t.Fatal(err)
	}
	if err = stop(); err != nil || out.String() != "remote\r\n" || sshContentRows(&out, 80, 24) != 24 {
		t.Fatalf("redirected console %q: %v", out.String(), err)
	}
}

func TestConnectionLabelWithUnknownRate(t *testing.T) {
	attached := mcpAttachSession{listed: mcpListedSession{Reference: "SER-1", Transport: "serial", Endpoint: "COM8", ID: "test-id"}}
	if label := attached.connectionInfo(context.Background(), "https://example.invalid/mcp").label(); label != "SER-1 | COM8" {
		t.Fatalf("unknown rate: %q", label)
	}
}

func TestSSHConnectionLabel(t *testing.T) {
	for _, tt := range []struct {
		target, peerIP, want string
	}{
		{"root@board:22", "192.0.2.8", "SSH-1 | root@192.0.2.8:22"},
		{"root@board:2222", "2001:db8::1", "SSH-1 | root@[2001:db8::1]:2222"},
		{"root@192.0.2.8:22", "192.0.2.8", "SSH-1 | root@192.0.2.8:22"},
		{"root@[2001:db8::1]:22", "2001:db8::1", "SSH-1 | root@[2001:db8::1]:22"},
		{"root@board:22", "", "SSH-1 | root@board:22"},
		{"root@board:22", "invalid", "SSH-1 | root@board:22"},
	} {
		info := connectionInfo{reference: "SSH-1", target: tt.target, peerIP: tt.peerIP}
		if got := info.label(); got != tt.want {
			t.Errorf("label = %q, want %q", got, tt.want)
		}
	}
}
