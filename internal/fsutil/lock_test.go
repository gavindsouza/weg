//go:build unix

package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locks", "a.lock")

	l, err := Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("lock file mode = %o, want 600", info.Mode().Perm())
	}

	got, ok, err := TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if ok || got != nil {
		t.Fatal("TryLock succeeded while the lock was held")
	}

	if err = l.Unlock(); err != nil {
		t.Fatal(err)
	}
	got, ok, err = TryLock(path)
	if err != nil || !ok {
		t.Fatalf("TryLock after Unlock = %v, %v", ok, err)
	}
	if err = got.Unlock(); err != nil {
		t.Fatal(err)
	}
}
