//go:build !linux && !darwin

package vault

import "errors"

func inodeStats(path string) (uint64, uint64, error) {
	return 0, 0, errors.New("inode statistics are not supported on this platform")
}
