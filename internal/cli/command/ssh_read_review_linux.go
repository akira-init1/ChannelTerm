package command

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// Verify the local operator domain before binding or sending a credential.
// A writable ancestor could redirect the client to an impostor socket. Only a
// root-owned sticky ancestor (typically /tmp) can contain a private test home.
func checkReviewDirectory(dir string) error {
	for path := dir; ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.IsDir() || (stat.Uid != uint32(os.Geteuid()) && stat.Uid != 0) {
			return errors.New("operator review requires trusted directory ownership without symlinks")
		}
		mode := info.Mode()
		if path == dir && (stat.Uid != uint32(os.Geteuid()) || mode.Perm()&0077 != 0) {
			return errors.New("operator review requires a private account-owned directory (0700)")
		}
		if mode.Perm()&0022 != 0 && (stat.Uid != 0 || mode&os.ModeSticky == 0 || path == filepath.Dir(dir)) {
			return errors.New("operator review requires protected parent directories for credentials and grants")
		}
		if path == filepath.Dir(path) {
			return nil
		}
	}
}

// Check the kernel-authenticated listener UID before transmitting the local
// management credential, including when a stale pathname points elsewhere.
func dialReviewSocket(ctx context.Context, path string) (net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	raw, err := conn.(*net.UnixConn).SyscallConn()
	if err == nil {
		var peer *unix.Ucred
		var peerErr error
		err = raw.Control(func(fd uintptr) {
			peer, peerErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		})
		if err == nil && peerErr == nil && peer != nil && peer.Uid == uint32(os.Geteuid()) {
			return conn, nil
		}
	}
	_ = conn.Close()
	return nil, errors.New("review listener does not identify the local operator account")
}
