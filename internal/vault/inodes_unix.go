//go:build linux || darwin

package vault

import "golang.org/x/sys/unix"

func inodeStats(path string) (uint64, uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	return uint64(st.Files), uint64(st.Ffree), nil
}
