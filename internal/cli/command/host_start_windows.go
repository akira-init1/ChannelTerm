package command

import (
	"golang.org/x/sys/windows"
	"os/exec"
	"syscall"
)

// A persistent Host must survive closing the originating Windows console.
func detachHostProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP, HideWindow: true}
}
