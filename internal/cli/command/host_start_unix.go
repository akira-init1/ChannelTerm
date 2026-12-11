//go:build !windows

package command

import (
	"os/exec"
	"syscall"
)

// Detach from the initiating terminal so closing it cannot signal the Host.
func detachHostProcess(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
