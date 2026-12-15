//go:build !windows

package command

import (
	"os/exec"
	"syscall"
)

const hostRefusedError = syscall.ECONNREFUSED

// Detach from the initiating terminal so closing it cannot signal the Host.
func detachHostProcess(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
