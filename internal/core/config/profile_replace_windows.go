package config

import "golang.org/x/sys/windows"

// The temporary file shares the destination volume. Excluding COPY_ALLOWED
// prevents replacement from degrading to copy-and-delete.
func replaceOrdinaryFile(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
