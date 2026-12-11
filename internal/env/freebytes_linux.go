package env

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// freeBytes returns the bytes free to an unprivileged user on dir's file
// system.
func freeBytes(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, fmt.Errorf("statfs %s: %w", dir, err)
	}
	if st.Bsize <= 0 {
		return 0, fmt.Errorf("statfs %s: block size %d", dir, st.Bsize)
	}
	return st.Bavail * uint64(st.Bsize), nil
}
