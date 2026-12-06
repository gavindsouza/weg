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
