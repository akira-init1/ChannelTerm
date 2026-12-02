package config

import (
	"errors"

	"golang.org/x/sys/windows"
)

// The name, including across Windows login sessions, exists only while a
// handle is held. No thread-affine mutex acquisition or abandoned-owner reset
// is needed. The handle is private to this process and is never inherited.
func reserveLocalExecution(name string) (func() error, error) {
	wide, err := windows.UTF16PtrFromString(`Global\` + name)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateEvent(nil, 0, 0, wide)
	if err != nil {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return nil, ErrChannelOwned
		}
		return nil, err
	}
	return func() error { return windows.CloseHandle(handle) }, nil
}
