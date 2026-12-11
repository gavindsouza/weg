//go:build unix

package frappe

import (
	"os"
	"strconv"
	"syscall"

	"github.com/gavindsouza/weg/internal/errs"
)

// pipeInode returns the inode number of f, which the helper compares with
// its descriptor 3 to tell weg's pipe from anything else there.
func pipeInode(f *os.File) (string, error) {
	info, err := f.Stat()
	if err != nil {
		return "", errs.Failure(errs.CodeFailure, "stat the helper's reply pipe", err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errs.Failure(errs.CodeFailure, "the helper's reply pipe reports no inode", nil)
	}
	return strconv.FormatUint(st.Ino, 10), nil
}
