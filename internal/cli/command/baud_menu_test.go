package command

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/cli/highlight"
	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestBaudChoices(t *testing.T) {
	v := menuView{info: connectionInfo{transport: "serial", reference: "SER-1", baud: 115200}, input: interactive.MenuInput{Page: interactive.MenuBaud}}
	view, full := v.render(79, 24)
	if !full || strings.Count(view, "●") != 1 || !strings.Contains(view, "Custom...") || !strings.Contains(view, "Baud>") {
		t.Fatal(view)
	}
	for i, want := range []int{1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200, 230400, 460800, 921600, 1500000} {
		v.input.Choice = strconv.Itoa(i + 1)
		got, err := baudChoice(v.input)
		if err != nil || got != want || !strings.Contains(view, fmt.Sprintf("[%d]", i+1)) || !strings.Contains(view, strconv.Itoa(want)) {
			t.Fatal(i, got, err, view)
		}
	}
	for _, test := range []struct {
		keys string
		want int
	}{
		{"b11", 921600}, {"bc250000", 250000}, {"b=8", 8}, {"b=12\x7f3", 13}, {"b13", 0}, {"bc0", 0}, {"b=4294967296", 0},
	} {
		var input interactive.MenuInput
		for _, key := range []byte(test.keys) {
			if action := input.Key(key); action != 0 {
				t.Fatalf("%s: unexpected action %q", test.keys, action)
			}
		}
		if input.Key('\r') != 'b' {
			t.Fatal("missing apply")
		}
		got, err := baudChoice(input)
		if got != test.want || (err != nil) != (test.want == 0) {
			t.Fatal(test.keys, got, err)
		}
	}
	v.info.baud = 250000
	if text, _ := v.render(79, 24); !strings.Contains(text, "Custom...  ●") {
		t.Fatal(text)
	}
	v.input = interactive.MenuInput{}
	v.info = connectionInfo{transport: "ssh", reference: "SSH-1", target: "root@host:22"}
	if text, _ := v.render(79, 24); strings.Contains(text, "[b]") {
		t.Fatal(text)
	}
}

func TestSharedBaudRequiresVisibleSeparateConfirmation(t *testing.T) {
	isolateOverview(t)
	var output bytes.Buffer
	profile := config.SerialProfile{Port: "COM4", BaudRate: 115200}
	info := connectionInfo{reference: "SER-1", target: profile.Port, serial: &profile, baud: profile.BaudRate}
	if text, _ := (menuView{info: info}).render(80, 24); strings.Contains(text, "[b]") || !strings.Contains(text, "115200  (Read only)") {
		t.Fatal("old Host offered baud control")
	}
	calls := 0
	info.setBaud = func(ctx context.Context, expected, rate int) (config.SerialProfile, error) {
		calls++
		if expected != 115200 || rate != 250000 {
			t.Fatalf("unexpected change %d -> %d", expected, rate)
		}
		next := profile
		next.BaudRate = rate
		return next, nil
	}
	display := &connectionDisplay{StatusLine: highlight.NewStatusLine(&output, info.fields()), info: info}
	defer display.Close()
	resize := func(cols, rows uint16) {
		t.Helper()
		if err := display.Resize(cols, rows); err != nil {
			t.Fatal(err)
		}
	}
	resize(80, 24)
	menu := newTerminalMenu(display, &sync.Mutex{}, newTerminalOutput(display, nil, nil, nil))
	d := &attachInputDispatcher{ctx: context.Background(), menu: menu}
	send := func(keys string) {
		t.Helper()
		if !d.menuKeys([]byte(keys)) {
			t.Fatal("unexpected exit")
		}
	}
	send("b=250000\ry")
	if calls != 0 || !strings.Contains(output.String(), "115200 -> 250000") {
		t.Fatal(output.String())
	}
	resize(24, 3)
	send("y")
	resize(80, 24)
	send("\x1b")
	expireMenuEscape(t, d)
	if calls != 0 || menu.input.Page != interactive.MenuHome {
		t.Fatal("hidden or cancelled change applied")
	}
	send("b=250000\r")
	send("y")
	if !strings.Contains(output.String(), "✓ Baud changed: 115200 → 250000") {
		t.Fatal(output.String())
	}
	if calls != 1 || menu.info.baud != 250000 || profile.BaudRate != 115200 {
		t.Fatal("invalid baud snapshot")
	}
}
