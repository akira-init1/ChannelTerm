package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/cli/highlight"
	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestTerminalMenuInputAndConfirmation(t *testing.T) {
	isolateOverview(t)
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	var output, remote bytes.Buffer
	info := connectionInfo{private: true, target: "root@board:2222", reference: "SSH-1"}
	display := &connectionDisplay{StatusLine: highlight.NewStatusLine(&output, info.fields()), info: info}
	if err := display.Resize(80, 24); err != nil {
		t.Fatal(err)
	}
	defer display.Close()
	var mu sync.Mutex
	menu := newTerminalMenu(display, &mu, newPromptTimestampRenderer(nil, nil, nil))
	d := &attachInputDispatcher{ctx: context.Background(), menu: menu, writeRemote: func(data []byte) error { _, err := remote.Write(data); return err }}
	send := func(keys string) {
		t.Helper()
		if !d.dispatch([]byte(keys)) {
			t.Fatalf("unexpected exit after %q", keys)
		}
		if keys == "\x1b" {
			expireMenuEscape(t, d)
		}
	}
	send("before\x1dn=dev-Ｘ\x7fＡ\rq")
	if menu.info.name != "dev-Ａ" || !menu.active {
		t.Fatal(menu.info.name)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("renaming created config: %v", err)
	}
	send("sy")
	if menu.input.Page != interactive.MenuSave {
		t.Fatal("pasted confirmation accepted")
	}
	send("\x1b")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancel created config: %v", err)
	}
	send("s")
	send("\r")
	if !menu.review.saved {
		t.Fatal(output.String())
	}
	send("\x1bignored")
	send("after")
	send("\x1d]")
	if remote.String() != "beforeafter\x1d" || strings.Contains(output.String(), "Escape cancelled") {
		t.Fatalf("remote %q", remote.String())
	}
	menu.info.target = "root@other:22"
	send("\x1ds")
	if !menu.input.Overwrite {
		t.Fatal("overwrite without explicit confirmation")
	}
	send("\r")
	verify := func(target string) {
		t.Helper()
		file, err := config.Load(path)
		if err != nil || file.SSH.Aliases["dev-Ａ"] != target {
			t.Fatalf("expected %s, got %+v, %v", target, file.SSH, err)
		}
	}
	verify("root@board:2222")
	if menu.input.Page != interactive.MenuSave || !strings.Contains(menu.notice, "Press y") {
		t.Fatal("Enter left the overwrite review")
	}
	if err := display.Resize(24, 3); err != nil {
		t.Fatal(err)
	}
	send("y")
	verify("root@board:2222")
	if err := display.Resize(80, 24); err != nil {
		t.Fatal(err)
	}
	send("y")
	verify("root@other:22")
	send("n")
	send("key\r")
	if menu.input.Page != interactive.MenuName || menu.notice == "" {
		t.Fatal("reserved alias accepted")
	}
	send("\x1b")
	send("t")
	if !menu.timestamps {
		t.Fatal("local time toggle ignored")
	}
	menu.info.private = false
	send("f")
	if menu.input.Page != interactive.MenuFiles {
		t.Fatal("missing files page")
	}
	send("\x1b")
	send("?")
	send("\x1b")
	send("\x1b")
	if menu.active || remote.String() != "beforeafter\x1d" {
		t.Fatal("input escaped the menu")
	}
}

func TestTerminalMenuSaveDraftAndReview(t *testing.T) {
	isolateOverview(t)
	t.Setenv("NO_COLOR", "1")
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	var renamed string
	profile := config.SerialProfile{Port: "COM4", BaudRate: 115200, DataBits: 8, Parity: "none", StopBits: "1", FlowControl: "none"}
	info := connectionInfo{reference: "SER-1", target: profile.Port, baud: profile.BaudRate, serial: &profile,
		rename: func(name string) error {
			renamed = name
			return nil
		},
	}
	display := &connectionDisplay{StatusLine: highlight.NewStatusLine(&output, info.fields()), info: info}
	defer display.Close()
	if err := display.Resize(80, 24); err != nil {
		t.Fatal(err)
	}
	menu := newTerminalMenu(display, &sync.Mutex{}, newPromptTimestampRenderer(nil, nil, nil))
	menu.device = "Test adapter"
	d := &attachInputDispatcher{ctx: context.Background(), menu: menu}
	step := func(keys string, want ...string) {
		t.Helper()
		output.Reset()
		if !d.dispatch([]byte(keys)) {
			t.Fatalf("unexpected exit on %q", keys)
		}
		if keys == "\x1b" {
			expireMenuEscape(t, d)
		}
		for _, s := range want {
			if !strings.Contains(output.String(), s) {
				t.Fatalf("missing %q after %q in %s", s, keys, output.String())
			}
		}
	}
	step("\x1d", "Not saved", "[Esc] Back")
	step("s", "Save Connection", "Enter a name", "imx6ull", "[Enter] Continue", "Alias>")
	step("COM4\r", "reserved")
	step("\x1b", "Not saved")
	step("s", "Alias>")
	step("lab\ry", "Save this connection?", "lab", "8N1", "[Enter] Save")
	step("\x1b", "Not saved")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || renamed != "" || menu.info.name != "" {
		t.Fatal("draft changed file or Session", err, renamed, menu.info.name)
	}
	step("s")
	step("lab\r")
	step("\r", "✓ Profile saved: lab", "Saved")
	if renamed != "lab" || menu.info.name != "lab" {
		t.Fatal("confirmed name missing from Session")
	}
	step("e", "Encoding>")
	if strings.Contains(output.String(), "Profile saved") {
		t.Fatal("stale feedback")
	}
	step("=gbk\r", "✓ Encoding changed: UTF-8 → GBK", "Modified")
	step("s", "1 setting changed", "UTF-8 → GBK", "[y] Update")
	step("\r", "Press y to update", "Update Profile")
	step("\x1b", "Modified")
	if stored := menu.info.withEncoding("").encoding; stored != "UTF-8" {
		t.Fatal("overwrite without y", stored)
	}
	changed := profile
	changed.BaudRate = 921600
	if err := menu.showBaud(changed); err != nil {
		t.Fatal(err)
	}
	step("s", "Update Profile", "2 settings changed", "115200 → 921600", "UTF-8 → GBK")
	if strings.Count(output.String(), " → ") != 2 {
		t.Fatal(output.String())
	}
	step("y", "✓ Profile saved: lab", "Saved")
	file, err := config.Load(path)
	if err != nil || file.Serial.Profiles["lab"] != changed || file.Preferences.SerialEncoding["lab"] != "GBK" {
		t.Fatal(file, err)
	}
	step("n=test\r", "✓ Alias changed: test", "Not saved")
}

func TestTerminalMenuCompactReviewKeepsAllValues(t *testing.T) {
	v := menuView{input: interactive.MenuInput{Page: interactive.MenuSave, Name: "lab", Overwrite: true}}
	v.path, v.exists = "config.toml", true
	v.add("Port", "COM4", "COM4")
	v.add("Baud", "9600", "115200")
	v.add("Encoding", "GBK", "UTF-8")
	if text, full := v.render(60, 11); !full || !strings.Contains(text, "9600 → 115200") ||
		!strings.Contains(text, "GBK → UTF-8") || !strings.Contains(text, "config.toml") || !strings.Contains(text, "[y] Update") {
		t.Fatal(text)
	}
	v.path = strings.Repeat("x", 150)
	if text, full := v.render(60, 11); full || !strings.Contains(text, "Expand to review") {
		t.Fatal(text)
	}
}

func TestTerminalMenuSSHSaveAndRenameFailures(t *testing.T) {
	isolateOverview(t)
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	renames := 0
	info := connectionInfo{reference: "SSH-1", target: "user@board:22", rename: func(string) error {
		renames++
		return errors.New("Host unavailable")
	}}
	display := &connectionDisplay{StatusLine: highlight.NewStatusLine(io.Discard, info.fields()), info: info}
	defer display.Close()
	if err := display.Resize(80, 24); err != nil {
		t.Fatal(err)
	}
	menu := newTerminalMenu(display, &sync.Mutex{}, newPromptTimestampRenderer(nil, nil, nil))
	ctx := context.Background()
	d := &attachInputDispatcher{ctx: ctx, menu: menu}
	send := func(keys string) {
		t.Helper()
		if !d.dispatch([]byte(keys)) {
			t.Fatalf("unexpected exit after %q", keys)
		}
	}
	send("\x1ds")
	send("lab\r")
	if err := config.StoreSSHAlias(path, "lab", "user@other:22", "UTF-8", config.File{}); err != nil {
		t.Fatal(err)
	}
	send("\r")
	if renames != 0 || menu.success || !strings.Contains(menu.notice, "changed") {
		t.Fatal("stale review applied", renames, menu.notice)
	}
	send("s")
	send("lab\r")
	if !menu.input.Overwrite || menu.review.changes != 1 || menu.review.rows[0].previous != "user@other:22" {
		t.Fatal("SSH target change missing", menu.review.rows)
	}
	send("y")
	file, err := config.Load(path)
	if err != nil || file.SSH.Aliases["lab"] != info.target || renames != 1 || menu.info.name != "" ||
		menu.success || !strings.Contains(menu.notice, "rename failed") {
		t.Fatal("partial success not reported", err, menu.notice)
	}
	menu.info.rename = func(string) error { renames++; return nil }
	send("s")
	send("lab\r")
	if menu.input.Overwrite || menu.input.Page != interactive.MenuSave || !menu.review.saved {
		t.Fatal("identical profile should only need a rename")
	}
	send("\r")
	if menu.info.name != "lab" || renames != 2 || !menu.success {
		t.Fatal(menu.notice)
	}
}

func TestSSHAliasInventoryAndValidation(t *testing.T) {
	isolateOverview(t)
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.StoreSSHAlias(path, "lab", "root@[::1]:2222", "UTF-8", config.File{}); err != nil {
		t.Fatal(err)
	}
	port, label := 22, ""
	user, host, err := resolveSSHArgument("lab", &port, &label, false)
	if err != nil || user != "root" || host != "::1" || port != 2222 || label != "lab" {
		t.Fatalf("%s %s %d %s %v", user, host, port, label, err)
	}
	if err := runSSH(context.Background(), []string{"lab", "-p", "22"}, nil, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "uses port") {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runSSHOverview(context.Background(), &out, overviewSources()); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(strings.Fields(out.String()), " ")
	if !strings.Contains(got, "lab Saved root@[::1]:2222 default") || !strings.Contains(got, "cterm ssh lab") {
		t.Fatal(got)
	}
	for _, bad := range []string{"SSH-1", "ser-2", "list", "a b", "-x", "a@b", "abc\x1b", "key"} {
		if validateConnectionAlias(bad, false) == nil {
			t.Errorf("unexpected alias %q", bad)
		}
	}
	if validateConnectionAlias("COM4", true) == nil {
		t.Fatal("accepted native serial port as profile")
	}
	if _, err := reviewProfile(connectionInfo{transport: "serial", reference: "SER-1", target: "COM4"}); err == nil {
		t.Fatal("invented missing serial settings")
	}
}
