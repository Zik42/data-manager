//go:build !linux && !darwin

package vault

import "errors"

func inodeStats(path string) (uint64, uint64, error) {
	return 0, 0, errors.New("inode statistics are not supported on this platform")
}

// sameFilesystem is not available on this platform; callers fall back to the
// rename error.
func sameFilesystem(a, b string) (bool, error) {
	return false, errors.New("filesystem identity is not supported on this platform")
}
