package command

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// Windows TCP dial errors wrap a Winsock code. The generic syscall
// constant is a different value and would leave stale Hosts in discovery.
const hostRefusedError = windows.WSAECONNREFUSED

// A persistent Host must survive closing the originating Windows console.
func detachHostProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP, HideWindow: true}
}
