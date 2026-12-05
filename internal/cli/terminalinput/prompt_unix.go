//go:build !windows

package terminalinput

import (
	"context"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// Polling a raw terminal lets cancellation restore termios without a lingering
// reader that could steal the next prompt's input. Navigation already arrives
// as escape sequences on these terminals.
func promptByteReader(ctx context.Context, input *os.File, _ bool) func() (byte, error) {
	fd := int(input.Fd())
	return func() (byte, error) {
		for {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
			n, err := unix.Poll(fds, 50)
			if errors.Is(err, unix.EINTR) {
				continue
			}
			if err != nil {
				return 0, err
			}
			if n == 0 {
				continue
			}
			if fds[0].Revents&unix.POLLNVAL != 0 {
				return 0, os.ErrClosed
			}
			var b [1]byte
			n, err = unix.Read(fd, b[:])
			if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
				continue
			}
			if err != nil {
				return 0, err
			}
			if n == 0 {
				return 0, io.EOF
			}
			return b[0], nil
		}
	}
}

// The local prompt is the only reader and the descriptor is already raw.
func discardQueuedInput(ctx context.Context, input *os.File) error {
	fd := int(input.Fd())
	var scratch [1024]byte
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, 0)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || n == 0 {
			return err
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			return io.EOF
		}
		n, err = unix.Read(fd, scratch[:])
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.EOF
		}
	}
}
