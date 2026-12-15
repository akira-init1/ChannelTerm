//go:build linux

package command

import (
	"context"
	"strings"
	"testing"
	"time"

	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

func TestSerialListTerminalUsesOverview(t *testing.T) {
	isolateOverview(t)
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	master, slave := newTestPTYPair(t)
	discover := func(context.Context) ([]serialtransport.Port, error) {
		return []serialtransport.Port{{Name: "/dev/ttyUSB0"}}, nil
	}
	if err := runSerialPortList(context.Background(), nil, slave, discover); err != nil {
		t.Fatal(err)
	}
	if err := master.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	data := make([]byte, 1024)
	for !strings.Contains(out.String(), "cterm serial /dev/ttyUSB0") {
		n, err := master.Read(data)
		if err != nil {
			t.Fatalf("read table: %v, %q", err, out.String())
		}
		out.Write(data[:n])
	}
	for _, want := range []string{"\x1b[38;2;76;105;128m╭─", "\x1b[1;38;2;132;196;222mSerial Ports", "VID:PID", "╰─", "\x1b[38;2;161;181;198mcterm serial /dev/ttyUSB0"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("terminal output: %q", out.String())
		}
	}
}
