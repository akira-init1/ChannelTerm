//go:build linux || darwin

package install

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Boot jobs always run under the original unprivileged account. A privileged
// invocation derives the target from the account database, never a manifest,
// shell argument or HOME controlled by the caller.
func startupUser(boot bool) (*user.User, error) {
	if boot && os.Geteuid() == 0 {
		id, err := strconv.ParseUint(os.Getenv("SUDO_UID"), 10, 32)
		if err != nil || id == 0 {
			return nil, errors.New("manage boot startup via sudo from the installing non-root account")
		}
		return user.LookupId(strconv.FormatUint(id, 10))
	}
	return user.Current()
}

func (m *Manager) verifyStartupTarget(boot bool) error {
	if !boot && os.Geteuid() == 0 {
		return errors.New("enable login startup as the installing non-root user")
	}
	if boot && os.Geteuid() == 0 {
		u, err := startupUser(true)
		if err != nil {
			return err
		}
		target, err := os.Stat(filepath.Join(u.HomeDir, ".local", "bin", "channelterm"))
		if err != nil {
			return err
		}
		if !target.Mode().IsRegular() || target.Mode()&0111 == 0 {
			return errors.New("expected an installed executable for the invoking user")
		}
		return nil
	}
	return m.verifyInstalledCommand()
}

type startupFile struct{ path, link, body string }

func platformAutostart(ctx context.Context, binary, action string, boot bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if boot && os.Geteuid() == 0 && os.Getenv("SUDO_UID") == "" && action != "enable" {
		return false, nil
	}
	u, err := startupUser(boot)
	if err != nil {
		return false, err
	}
	if boot {
		binary = filepath.Join(u.HomeDir, ".local", "bin", "channelterm")
	}
	job, err := unixStartupFile(runtime.GOOS, u, binary, boot)
	if err != nil {
		return false, err
	}
	enabled, err := job.check()
	if err != nil {
		return false, err
	}
	if action == "status" || enabled == (action == "enable") {
		return enabled, nil
	}
	if boot && os.Geteuid() != 0 {
		return false, fmt.Errorf("boot registration requires administrator rights; run sudo ~/.local/bin/channelterm mcp autostart %s --boot as the installing user", action)
	}
	return job.change(action == "enable")
}

func unixStartupFile(platform string, u *user.User, binary string, boot bool) (startupFile, error) {
	var job startupFile
	if !filepath.IsAbs(binary) || strings.ContainsAny(binary+u.Username, "\x00\r\n") {
		return job, errors.New("invalid startup path or user")
	}
	if platform == "darwin" {
		dir, label := filepath.Join(u.HomeDir, "Library", "LaunchAgents"), "io.channelterm.host"
		account := ""
		if boot {
			dir = "/Library/LaunchDaemons"
			label += "." + u.Uid
			account = "<key>UserName</key><string>" + xmlText(u.Username) + "</string>\n"
		}
		job.path = filepath.Join(dir, label+".plist")
		job.body = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
%s<key>ProgramArguments</key>
<array><string>%s</string><string>mcp</string><string>autostart</string><string>run</string></array>
<key>RunAtLoad</key><true/>
</dict></plist>
`, label, account, xmlText(binary))
		return job, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil && !boot {
		return job, err
	}
	dir = filepath.Join(dir, "systemd", "user")
	target, name, account := "default.target", "channelterm-host.service", ""
	if boot {
		dir = "/etc/systemd/system"
		target = "multi-user.target"
		name = "channelterm-host-" + u.Uid + ".service"
		account = "User=" + u.Uid + "\n"
	}
	if strings.ContainsAny(binary, "$") {
		return job, errors.New("systemd startup requires an executable path without dollar signs")
	}
	job.path = filepath.Join(dir, name)
	job.link = filepath.Join(dir, target+".wants", name)
	escaped := strings.ReplaceAll(binary, "%", "%%")
	job.body = fmt.Sprintf("[Unit]\nDescription=ChannelTerm HTTP Host\n[Service]\n%sExecStart=%s mcp autostart run\n[Install]\nWantedBy=%s\n", account, strconv.Quote(escaped), target)
	return job, nil
}

func xmlText(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// Reject modified files or redirected links instead of adopting or deleting
// entries installed by someone else.
func (j startupFile) check() (bool, error) {
	info, err := os.Lstat(j.path)
	if errors.Is(err, os.ErrNotExist) {
		if j.link != "" {
			if _, e := os.Lstat(j.link); !errors.Is(e, os.ErrNotExist) {
				return false, fmt.Errorf("unexpected startup link %s", j.link)
			}
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() != int64(len(j.body)) {
		return false, fmt.Errorf("unmanaged startup file %s", j.path)
	}
	data, err := os.ReadFile(j.path)
	if err != nil {
		return false, err
	}
	if string(data) != j.body {
		return false, fmt.Errorf("modified startup file %s", j.path)
	}
	if j.link != "" {
		target, err := os.Readlink(j.link)
		if err != nil || target != j.path {
			return false, fmt.Errorf("missing or modified startup link %s", j.link)
		}
	}
	return true, nil
}

func (j startupFile) change(enable bool) (bool, error) {
	if !enable {
		if j.link != "" {
			if err := os.Remove(j.link); err != nil {
				return false, err
			}
		}
		if err := os.Remove(j.path); err != nil {
			if j.link != "" {
				_ = os.Symlink(j.path, j.link)
			}
			return false, err
		}
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(j.path), 0755); err != nil {
		return false, err
	}
	if j.link != "" {
		if err := os.MkdirAll(filepath.Dir(j.link), 0755); err != nil {
			return false, err
		}
	}
	f, err := os.OpenFile(j.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return false, err
	}
	_, err = f.WriteString(j.body)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil && j.link != "" {
		err = os.Symlink(j.path, j.link)
	}
	if err != nil {
		_ = os.Remove(j.path)
		return false, err
	}
	return true, nil
}
