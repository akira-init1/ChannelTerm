//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package config

import (
	"errors"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Use the fixed system directory, independent of the launching account's home,
// TMPDIR or cache preferences. Only the account or the administrator may own
// the permanent inode. An untrusted creator could unlink its own file in a
// sticky directory and substitute another inode during someone else's use.
func reserveLocalExecution(name string) (func() error, error) {
	path := filepath.Join("/var/tmp", name+".lock")
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0444)
	if err != nil {
		return nil, err
	}
	closeFD := func() error { return unix.Close(fd) }
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil {
		return nil, errors.Join(err, closeFD())
	}
	if info.Mode&unix.S_IFMT != unix.S_IFREG || info.Nlink != 1 || info.Uid != 0 && info.Uid != uint32(unix.Geteuid()) {
		return nil, errors.Join(errors.New("invalid local execution reservation file"), closeFD())
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			err = ErrChannelOwned
		}
		return nil, errors.Join(err, closeFD())
	}
	return closeFD, nil
}
