// Package fsutil provides filesystem utilities with safety guarantees.
package fsutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// AtomicWrite writes data to a file atomically.
// It writes to a uniquely named temporary file in the same directory, then
// renames it to the target path, so the file is never partially written and
// concurrent writers to one path never share a temporary file.
func AtomicWrite(path string, data []byte, perm os.FileMode) (err error) {
	// Project directories are created 0755.
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}

	// The same directory keeps the rename on one filesystem.
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	defer func() {
		if err != nil {
			if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				err = errors.Join(err, fmt.Errorf("remove temp file: %w", rmErr))
			}
		}
	}()

	if _, err = tmp.Write(data); err != nil {
		return closeAfter(tmp, fmt.Errorf("write temp file: %w", err))
	}
	if err = tmp.Sync(); err != nil {
		return closeAfter(tmp, fmt.Errorf("sync temp file: %w", err))
	}
	if err = tmp.Chmod(perm); err != nil {
		return closeAfter(tmp, fmt.Errorf("set permissions on temp file: %w", err))
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err = os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename temp file to %s: %w", path, err)
	}
	return nil
}

// closeAfter closes f and joins any close error to err.
func closeAfter(f *os.File, err error) error {
	if cerr := f.Close(); cerr != nil {
		return errors.Join(err, fmt.Errorf("close temp file: %w", cerr))
	}
	return err
}

// AtomicWriteString writes a string to a file atomically.
func AtomicWriteString(path string, content string, perm os.FileMode) error {
	return AtomicWrite(path, []byte(content), perm)
}

// SafeWrite writes data to a file, creating a backup first if the file exists.
// Use this for critical config files where you want recovery options.
func SafeWrite(path string, data []byte, perm os.FileMode) error {
	if _, err := os.Stat(path); err == nil {
		if err := copyFile(path, path+".bak"); err != nil {
			return fmt.Errorf("create backup: %w", err)
		}
	}
	return AtomicWrite(path, data, perm)
}

// FileExists checks if a regular file (not a directory) exists at path.
func FileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// DirExists checks if a directory exists at path.
func DirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// copyFile copies src to dst atomically, keeping the source permissions.
func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read %s: %w", src, err)
	}
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("stat %s: %w", src, err)
	}
	return AtomicWrite(dst, data, info.Mode().Perm())
}
