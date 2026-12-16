package command

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/highlight"
	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// Simulate the dispatcher's timeout without sleeping in unit tests.
func expireMenuEscape(t *testing.T, d *attachInputDispatcher) {
	t.Helper()
	if !d.menu.input.PendingEscape() || !d.menuKeys([]byte{interactive.DefaultEscapeByte}) {
		t.Fatal("standalone Esc did not cancel")
	}
}

func menuFixture(t *testing.T) (*attachInputDispatcher, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	t.Setenv("NO_COLOR", "1")
	var output, remote bytes.Buffer
	p := config.SerialProfile{Port: "COM4", BaudRate: 115200, DataBits: 8, Parity: "none", StopBits: "1", FlowControl: "none"}
	info := connectionInfo{private: true, configPath: filepath.Join(t.TempDir(), "config.toml"), target: p.Port, serial: &p, reference: "SER-1", baud: p.BaudRate}
	info.setBaud = func(_ context.Context, _, next int) (config.SerialProfile, error) {
		changed := p
		changed.BaudRate = next
		return changed, nil
	}
	display := &connectionDisplay{StatusLine: highlight.NewStatusLine(&output, info.fields()), info: info}
	if err := display.Resize(80, 24); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { display.Close() })
	menu := newTerminalMenu(display, &sync.Mutex{}, newPromptTimestampRenderer(nil, nil, nil))
	menu.device = "Fake"
	d := &attachInputDispatcher{ctx: context.Background(), menu: menu, writeRemote: func(data []byte) error { _, err := remote.Write(data); return err }}
	return d, &output, &remote
}

func TestMenuSafetyArrowsStayLocal(t *testing.T) {
	for _, chunks := range [][]string{{"\x1b[A"}, {"\x1b", "[", "A"}, {"\x1bO", "D"}, {"\x1b[1;", "5C"}} {
		d, _, remote := menuFixture(t)
		d.dispatch([]byte{interactive.DefaultEscapeByte})
		for _, part := range chunks {
			d.dispatch([]byte(part))
		}
		if !d.menu.active || remote.Len() != 0 {
			t.Errorf("arrow %q left menu or sent %q", chunks, remote.String())
		}
	}
	d, _, _ := menuFixture(t)
	d.dispatch([]byte("\x1dn=lab\x1b[D"))
	if d.menu.input.Name != "lab" {
		t.Fatal("lost alias draft")
	}
}

func TestMenuSafetySplitPaste(t *testing.T) {
	d, _, _ := menuFixture(t)
	d.dispatch([]byte("\x1ds"))
	d.dispatch([]byte(strings.Repeat("a", 31) + "\r"))
	d.dispatch([]byte("\n"))
	if _, err := os.Stat(d.menu.info.configPath); !os.IsNotExist(err) || d.menu.input.Page != interactive.MenuSave {
		t.Fatal("split CRLF confirmed the save")
	}
	d.dispatch([]byte("\x1b[20"))
	d.dispatch([]byte("0~y\r\n\x1b[201~"))
	if d.menu.input.Page != interactive.MenuSave || d.menu.info.name != "" {
		t.Fatal("pasted text confirmed or cancelled the save")
	}
	d.dispatch([]byte("\r"))
	if !d.menu.review.saved {
		t.Fatal("separate Enter did not save")
	}
}

func TestMenuSafetyBracketedAliasPaste(t *testing.T) {
	d, _, remote := menuFixture(t)
	for _, part := range []string{"\x1ds", "\x1b[20", "0~test-board\r", "\ny\r", "\x1b[201~"} {
		d.dispatch([]byte(part))
	}
	if d.menu.input.Page != interactive.MenuSaveName || d.menu.input.Name != "test-board" || remote.Len() != 0 {
		t.Fatal(d.menu.input, remote.String())
	}
	d.dispatch([]byte("\r"))
	if d.menu.input.Page != interactive.MenuSave || d.menu.info.name != "" {
		t.Fatal("expected a local draft review")
	}
}

func TestMenuSafetySharedRateRefresh(t *testing.T) {
	d, out, _ := menuFixture(t)
	m := d.menu
	m.info.private = false
	current := *m.info.serial
	m.info.readBaud = func(context.Context) (config.SerialProfile, error) { return current, nil }
	d.dispatch([]byte("\x1db"))
	current.BaudRate = 9600
	d.dispatch([]byte("8\r"))
	if !strings.Contains(out.String(), "9600 -> 115200") || !strings.Contains(out.String(), "[y] Apply") {
		t.Fatal(out.String())
	}
	// A low-resolution clock can give a queued key and the review the same tick.
	for _, offset := range []time.Duration{-time.Millisecond, 0} {
		d.dispatchRead(attachInputResult{data: []byte("y"), readAt: m.reviewReady.Add(offset)})
	}
	d.dispatch([]byte("\x1b[200~y\x1b[201~"))
	d.dispatch([]byte("\r"))
	if m.info.baud != 9600 || m.input.Page != interactive.MenuConfirmBaud || !strings.Contains(m.notice, "Press y") {
		t.Fatal(m.notice, m.info.baud)
	}
	d.dispatchRead(attachInputResult{data: []byte("y"), readAt: m.reviewReady.Add(time.Second)})
	if m.info.baud != 115200 || !m.success {
		t.Fatal("fresh confirmation failed")
	}
	m.info.setBaud = nil
	d.dispatch([]byte("b"))
	if !strings.Contains(m.notice, "Update the Host") {
		t.Fatal(m.notice)
	}
}

func TestMenuSafetyUnverifiedBaudCannotReportUnchanged(t *testing.T) {
	d, _, _ := menuFixture(t)
	d.menu.info.private = false
	d.menu.info.readBaud = func(context.Context) (config.SerialProfile, error) {
		return config.SerialProfile{}, context.DeadlineExceeded
	}
	d.dispatch([]byte("\x1db=115200\r"))
	if !strings.Contains(d.menu.notice, "deadline") || d.menu.success {
		t.Fatal(d.menu.notice)
	}
}

func TestMenuSafetyAliasLimit(t *testing.T) {
	for _, page := range []string{"n", "s"} {
		d, _, _ := menuFixture(t)
		d.dispatch([]byte("\x1d" + page))
		d.dispatch([]byte(strings.Repeat("x", 128)))
		d.dispatch([]byte("y"))
		d.dispatch([]byte("\r"))
		if d.menu.info.name != "" || d.menu.input.Page == interactive.MenuSave || !strings.Contains(d.menu.notice, "128") {
			t.Fatal("truncated alias accepted", d.menu.notice)
		}
		d.dispatch([]byte("\x7f\r"))
		if d.menu.info.name == "" && d.menu.input.Page != interactive.MenuSave {
			t.Fatal("could not correct alias")
		}
	}
}

func TestMenuSafetyConfigErrorKeepsLiveResult(t *testing.T) {
	d, out, _ := menuFixture(t)
	if err := os.WriteFile(d.menu.info.configPath, []byte("broken = ["), 0600); err != nil {
		t.Fatal(err)
	}
	d.dispatch([]byte("\x1db11\r"))
	for _, want := range []string{"Unavailable", "Baud changed: 115200 → 921600"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
	d.dispatch([]byte("s"))
	if d.menu.input.Page != interactive.MenuHome {
		t.Fatal("unavailable profile opened editor")
	}
}
