package ssh

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var replaceHostKeyFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

// ReplaceFileW retains the destination's access controls, including explicit
// rules different from the directory's inherited permissions.
func publishHostKeyFile(source, destination string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	ok, _, err := replaceHostKeyFile.Call(uintptr(unsafe.Pointer(to)), uintptr(unsafe.Pointer(from)), 0, 0, 0, 0)
	if ok == 0 {
		return err
	}
	return nil
}
