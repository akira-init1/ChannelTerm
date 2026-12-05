//go:build !windows

package mcp

import "os/exec"

// hideDesktopHelper needs no console suppression on non-Windows subprocesses.
func hideDesktopHelper(_ *exec.Cmd) {}
