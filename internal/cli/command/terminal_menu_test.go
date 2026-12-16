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
	send("s")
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
