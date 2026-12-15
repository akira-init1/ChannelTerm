//go:build linux

package command

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestTerminalMenuSSHPTY(t *testing.T) {
	isolateOverview(t)
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	args := sshHostnameArgs(t)
	p := startSSHPTYProcess(t, append(append([]string{"ssh"}, args[:7]...), "--private"))
	p.wait(0, "test-shell$ ")
	step := func(keys, want string) {
		t.Helper()
		start := len(p.output.String())
		p.write(keys)
		p.wait(start, want)
	}
	step("\x1d", "ChannelTerm>")
	step("n=imx6ull\r", "imx6ull")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rename persisted: %v", err)
	}
	step("s", "Save this connection?")
	step("\r", "Saved")
	step("\x1b", " imx6ull ")
	step("\x1d", "ChannelTerm>")
	step("\x1b", "\x1b[?1049l")
	p.write("\x1dq")
	p.waitExit(true)
	if strings.Contains(p.output.String(), "Escape cancelled") {
		t.Fatal("menu leaked into terminal")
	}
	file, err := config.Load(path)
	if err != nil || file.SSH.Aliases["imx6ull"] != "test-user@localhost:"+args[2] || len(file.SSH.Bindings) != 0 {
		t.Fatalf("saved alias %v, %v", file.SSH, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), args[4]) {
		t.Fatal("saved a private key path")
	}
}

func TestTerminalMenuConnectSSHByAliasPTY(t *testing.T) {
	isolateOverview(t)
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	args := sshHostnameArgs(t)
	if err := config.StoreSSHAlias(path, "lab", "test-user@localhost:"+args[2], config.File{}); err != nil {
		t.Fatal(err)
	}
	p := startSSHPTYProcess(t, append(append([]string{"ssh", "lab"}, args[3:7]...), "--private"))
	p.wait(0, " lab ")
	p.wait(0, "test-shell$ ")
	p.write("\x1dq")
	p.waitExit(true)
}
