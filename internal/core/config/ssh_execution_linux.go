package config

import (
	"errors"

	"golang.org/x/sys/unix"
)

// A bound abstract socket reserves a name in the local network namespace. No
// listener or filesystem entry exists, and process exit drops the reservation.
func reserveLocalExecution(name string) (func() error, error) {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.Bind(fd, &unix.SockaddrUnix{Name: "@" + name}); err != nil {
		_ = unix.Close(fd)
		if errors.Is(err, unix.EADDRINUSE) {
			return nil, ErrChannelOwned
		}
		return nil, err
	}
	return func() error { return unix.Close(fd) }, nil
}
