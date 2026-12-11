//go:build unix

package fsutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// FileLock is an exclusive advisory lock held on a lock file.
type FileLock struct {
	f *os.File
}

// Lock blocks until it holds an exclusive lock on the file at path, creating
// the file with mode 0600 when it does not exist.
func Lock(path string) (*FileLock, error) {
	l, _, err := acquire(path, syscall.LOCK_EX)
	return l, err
}

// TryLock takes the lock without blocking. It reports false, with no error,
// when another holder has it.
func TryLock(path string) (*FileLock, bool, error) {
	return acquire(path, syscall.LOCK_EX|syscall.LOCK_NB)
}

func acquire(path string, how int) (*FileLock, bool, error) {
	f, err := openLockFile(path)
	if err != nil {
		return nil, false, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), how)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		cerr := f.Close()
		if cerr != nil {
			cerr = fmt.Errorf("close lock file: %w", cerr)
		}
		if errors.Is(err, syscall.EWOULDBLOCK) && how&syscall.LOCK_NB != 0 {
			return nil, false, cerr
		}
		return nil, false, errors.Join(fmt.Errorf("lock %s: %w", path, err), cerr)
	}
	return &FileLock{f: f}, true, nil
}

func openLockFile(path string) (*os.File, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create directory %s: %w", dir, err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file %s: %w", path, err)
	}
	return f, nil
}

// Unlock releases the lock. The lock is also released when the process exits.
func (l *FileLock) Unlock() error {
	ferr := syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	cerr := l.f.Close()
	if ferr != nil {
		ferr = fmt.Errorf("unlock %s: %w", l.f.Name(), ferr)
	}
	if cerr != nil {
		cerr = fmt.Errorf("close lock file: %w", cerr)
	}
	return errors.Join(ferr, cerr)
}
