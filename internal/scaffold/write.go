package scaffold

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// Write writes files below dir. It first checks every target and refuses,
// naming the file, when any exists, so a refusal leaves dir untouched. Parent
// directories are created, files are written atomically at 0644.
func Write(dir string, files []File) error {
	for _, f := range files {
		target := filepath.Join(dir, filepath.FromSlash(f.Path))
		if _, err := os.Lstat(target); err == nil {
			return errs.Usage(errs.CodeUsage, f.Path+" already exists; nothing was written")
		} else if !errors.Is(err, fs.ErrNotExist) {
			return errs.Failure(errs.CodeFailure, "check "+f.Path, err)
		}
	}
	for _, f := range files {
		target := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := fsutil.MkdirAll(filepath.Dir(target)); err != nil {
			return errs.Failure(errs.CodeFailure, "create the directory for "+f.Path, err)
		}
		if err := fsutil.AtomicWrite(target, f.Data, 0o644); err != nil {
			return errs.Failure(errs.CodeFailure, "write "+f.Path, err)
		}
	}
	return nil
}
