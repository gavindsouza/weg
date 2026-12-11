package fsutil

import (
	"errors"
	"fmt"
	"os"
)

// MkdirAll creates path and any missing parents with mode 0755, the mode of
// project directories.
func MkdirAll(path string) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", path, err)
	}
	return nil
}

// Remove removes the file or empty directory at path. A missing path
// reports an error that satisfies errors.Is(err, fs.ErrNotExist).
func Remove(path string) error {
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

// RemoveAll removes path and everything below it. A missing path is not an
// error.
func RemoveAll(path string) error {
	if err := os.RemoveAll(path); err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

// Rename moves oldpath to newpath, which must not be an existing
// directory, on the same file system.
func Rename(oldpath, newpath string) error {
	if err := os.Rename(oldpath, newpath); err != nil {
		return fmt.Errorf("rename %s to %s: %w", oldpath, newpath, err)
	}
	return nil
}

// AppendSync appends data to the file at path and syncs it to disk. A file
// that does not exist is created with perm. With nil data it only creates
// the file.
func AppendSync(path string, data []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, perm)
	if err != nil {
		return fmt.Errorf("open %s for append: %w", path, err)
	}
	var werr error
	if _, err := f.Write(data); err != nil {
		werr = fmt.Errorf("append to %s: %w", path, err)
	} else if err := f.Sync(); err != nil {
		werr = fmt.Errorf("sync %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		werr = errors.Join(werr, fmt.Errorf("close %s: %w", path, err))
	}
	return werr
}

// Chmod sets the permission bits of path to mode.
func Chmod(path string, mode os.FileMode) error {
	if err := os.Chmod(path, mode); err != nil {
		return fmt.Errorf("set permissions on %s: %w", path, err)
	}
	return nil
}

// OpenAppend opens the file at path for appending, creating it with mode
// 0600 when it does not exist. The caller closes it. It suits a log that a
// started process writes to directly.
func OpenAppend(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open %s for append: %w", path, err)
	}
	return f, nil
}

// CreateTemp creates a new, empty file with mode 0600 in dir (the system
// temporary directory when dir is empty), named by pattern as
// os.CreateTemp names it, and returns its path. The caller removes it.
func CreateTemp(dir, pattern string) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", fmt.Errorf("create temporary file: %w", err)
	}
	path := f.Name()
	if err := f.Close(); err != nil {
		return "", errors.Join(fmt.Errorf("close %s: %w", path, err), Remove(path))
	}
	return path, nil
}
