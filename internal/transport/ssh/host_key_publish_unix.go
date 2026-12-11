//go:build !windows

package ssh

import "os"

// The sibling temporary file is private to its owner.
func publishHostKeyFile(source, destination string) error {
	return os.Rename(source, destination)
}
