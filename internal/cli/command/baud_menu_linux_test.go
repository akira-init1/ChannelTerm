//go:build linux

package command

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"golang.org/x/sys/unix"
)

// Check the actual kernel rate, not just the label painted by the CLI.
func checkPTYBaud(t *testing.T, slave *os.File, want uint32) {
	t.Helper()
	mode, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS2)
	if err != nil {
		t.Fatal(err)
	}
	if mode.Ospeed != want || mode.Ispeed != want {
		t.Fatalf("PTY speeds %d/%d, want %d", mode.Ispeed, mode.Ospeed, want)
	}
}

func TestPrivateBaudMenuPTY(t *testing.T) {
	isolateOverview(t)
	_, slave := newTestPTYPair(t)
	p := startSSHPTYProcess(t, []string{"serial", "--port", slave.Name(), "--label", "board"})
	p.wait(0, " | 115200 | private")
	step := func(keys, want string) {
		t.Helper()
		start := len(p.output.String())
		p.write(keys)
		p.wait(start, want)
	}
	step("\x1db", "Baud>")
	step("11\r", "ChannelTerm>")
	checkPTYBaud(t, slave, 921600)
	step("bc", "New baud>")
	step("0\r", "positive")
	checkPTYBaud(t, slave, 921600)
	step("250000\r", "ChannelTerm>")
	checkPTYBaud(t, slave, 250000)
	step("\x1b", " | 250000 | private")
	step("\x1db=57600\r", "ChannelTerm>")
	checkPTYBaud(t, slave, 57600)
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	if file, err := config.Load(path); err == nil && len(file.Serial.Profiles) != 0 {
		t.Fatal("changed the config before confirmation")
	}
	step("s", "Save this connection?")
	step("y", "Saved")
	saved, err := config.Load(path)
	if err != nil || saved.Serial.Profiles["board"].BaudRate != 57600 {
		t.Fatal(saved, err)
	}
	step("\x1b", " | 57600 | private")
	p.write("\x1dq")
	p.waitExit(true)
}

func checkSharedBaudMenu(t *testing.T, ctx context.Context, application *app.Application, endpoint string, opened mcpListedSession, slave *os.File, p *sshPTYProcess, path string) {
	t.Helper()
	host, err := localSSHHostEndpoint(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	req := sshSetupMessage{Kind: "serial-baud", MCPPath: host.EscapedPath(), SessionID: opened.ID, Reference: opened.Reference, ExpectedBaud: 9600, BaudRate: 115200, Approved: true}
	for _, invalidate := range []func(*sshSetupMessage){
		func(r *sshSetupMessage) { r.Approved = false },
		func(r *sshSetupMessage) { r.MCPPath += "-wrong" },
		func(r *sshSetupMessage) { r.SessionID = opened.Reference },
		func(r *sshSetupMessage) { r.Reference = "SER-2" },
		func(r *sshSetupMessage) { r.ExpectedBaud = 4800 },
		func(r *sshSetupMessage) { r.BaudRate = -1 },
	} {
		bad := req
		invalidate(&bad)
		if _, err := localHostRequest(ctx, host.Host, bad); err == nil {
			t.Fatalf("accepted invalid request: %+v", bad)
		}
		checkPTYBaud(t, slave, 9600)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := application.SetSerialBaudRate(cancelled, opened.ID, opened.Reference, 9600, 115200); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, typ := range []app.LeaseType{app.LeaseTypeFileTransfer, app.LeaseTypeDebug, app.LeaseTypeTerminal} {
		if _, err := application.AcquireLease(opened.ID, "fixture", typ); err != nil {
			t.Fatal(err)
		}
		if _, err := localHostRequest(ctx, host.Host, req); err == nil || !strings.Contains(err.Error(), "locked by "+string(typ)) {
			t.Fatal(typ, err)
		}
		if err := application.ReleaseLease(opened.ID, "fixture"); err != nil {
			t.Fatal(err)
		}
		checkPTYBaud(t, slave, 9600)
	}
	step := func(keys, want string) {
		t.Helper()
		start := len(p.output.String())
		p.write(keys)
		p.wait(start, want)
	}
	step("\x1db11\r", "Apply to shared port?")
	step("\r", "Press y to apply")
	step("\x1b", "ChannelTerm>")
	checkPTYBaud(t, slave, 9600)
	// Another window changed the port after this menu opened. Selecting
	// the old value must now ask to change back, even if it was cached.
	if _, err := localHostRequest(ctx, host.Host, req); err != nil {
		t.Fatal(err)
	}
	step("b4\r", "115200 -> 9600")
	step("n", "ChannelTerm>")
	checkPTYBaud(t, slave, 115200)
	step("b11\r", "115200 -> 921600")
	step("y", "ChannelTerm>")
	checkPTYBaud(t, slave, 921600)
	if got := localSerialBaud(ctx, endpoint, opened.ID); got != 921600 {
		t.Fatalf("Host reported %d", got)
	}
	step("s", "Overwrite this alias?")
	// A second operator changes the rate while this window is reviewing.
	req.ExpectedBaud = 921600
	if _, err := localHostRequest(ctx, host.Host, req); err != nil {
		t.Fatal(err)
	}
	step("y", "press s to review again")
	checkPTYBaud(t, slave, 115200)
	checkSaved := func(want int) {
		t.Helper()
		file, err := config.Load(path)
		if err != nil || file.Serial.Profiles["console"].BaudRate != want {
			t.Fatal(file.Serial, err)
		}
	}
	checkSaved(9600)
	step("s", "Overwrite this alias?")
	step("y", "Saved")
	checkSaved(115200)
	step("\x1b", " | 115200")

	// Two operators reviewed the same starting rate. Only one can win.
	results := make(chan error, 2)
	for _, rate := range []int{38400, 57600} {
		go func() {
			_, err := application.SetSerialBaudRate(ctx, opened.ID, opened.Reference, 115200, rate)
			results <- err
		}()
	}
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatalf("expected one stale change, got %v and %v", first, second)
	}
	current, ok := application.SerialBaudRate(opened.ID)
	if !ok || (current != 38400 && current != 57600) {
		t.Fatalf("unexpected final baud %d", current)
	}
	checkPTYBaud(t, slave, uint32(current))
	step("\x1d", "ChannelTerm>")
	step("\x1b", fmt.Sprintf(" | %d", current))
	checkSaved(115200)
}
