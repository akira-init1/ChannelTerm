//go:build !windows

package ssh

import "os"

func protectIdentityPath(path string, directory bool) error {
	if directory {
		return os.Chmod(path, 0700)
	}
	return os.Chmod(path, 0600)
}
