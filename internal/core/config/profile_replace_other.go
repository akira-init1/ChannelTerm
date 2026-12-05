//go:build !windows

package config

import (
	"errors"
	"os"
	"syscall"
)

func replaceOrdinaryFile(from, to string) error {
	info, err := os.Lstat(to)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0200 == 0 {
			return os.ErrPermission
		}
	}
	return os.Rename(from, to)
}
