package fsutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMkdirAll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b")
	if err := MkdirAll(path); err != nil {
		t.Fatal(err)
	}
	if !DirExists(path) {
		t.Fatalf("%s was not created", path)
	}
	// An existing directory is not an error.
	if err := MkdirAll(path); err != nil {
		t.Errorf("second MkdirAll: %v", err)
	}
}

func TestMkdirAllBelowFileFails(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(filepath.Join(blocker, "sub")); err == nil {
		t.Fatal("expected an error creating a directory below a regular file")
	}
}

func TestRemoveMissingIsNotExist(t *testing.T) {
	err := Remove(filepath.Join(t.TempDir(), "missing"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Remove of a missing path = %v, want fs.ErrNotExist", err)
	}
}

func TestRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s still exists: %v", path, err)
	}
}

func TestRemoveAll(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tree")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s still exists: %v", dir, err)
	}
	if err := RemoveAll(dir); err != nil {
		t.Errorf("RemoveAll of a missing path: %v", err)
	}
}

func TestRenameMovesADirectory(t *testing.T) {
	tmp := t.TempDir()
	from, to := filepath.Join(tmp, "env"), filepath.Join(tmp, "env.15")
	if err := os.MkdirAll(filepath.Join(from, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if DirExists(from) || !DirExists(filepath.Join(to, "bin")) {
		t.Errorf("after Rename: %s exists %v, %s/bin exists %v",
			from, DirExists(from), to, DirExists(filepath.Join(to, "bin")))
	}
	if err := Rename(from, to); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Rename of a missing path = %v, want fs.ErrNotExist", err)
	}
}

func TestAppendSyncConcatenates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	if err := AppendSync(path, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AppendSync(path, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "one\ntwo\n" {
		t.Errorf("content = %q, want %q", got, "one\ntwo\n")
	}
}

func TestAppendSyncNilCreatesEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marker")
	if err := AppendSync(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 0 {
		t.Errorf("size = %d, want 0", info.Size())
	}
}

func TestAppendSyncModeOnCreate(t *testing.T) {
	for _, perm := range []os.FileMode{0o600, 0o640} {
		path := filepath.Join(t.TempDir(), "f")
		if err := AppendSync(path, []byte("x"), perm); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != perm {
			t.Errorf("mode = %o, want %o", info.Mode().Perm(), perm)
		}
	}
}

func TestCreateTemp(t *testing.T) {
	dir := t.TempDir()
	path, err := CreateTemp(dir, "reply-*.json")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != dir {
		t.Errorf("CreateTemp made %s, want it in %s", path, dir)
	}
	if name := filepath.Base(path); !strings.HasPrefix(name, "reply-") || !strings.HasSuffix(name, ".json") {
		t.Errorf("name %q does not follow the pattern", name)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 0 || info.Mode().Perm() != 0o600 {
		t.Errorf("size %d mode %v, want an empty 0600 file", info.Size(), info.Mode().Perm())
	}
	other, err := CreateTemp(dir, "reply-*.json")
	if err != nil {
		t.Fatal(err)
	}
	if other == path {
		t.Errorf("two calls returned the same path %s", path)
	}
}

func TestCreateTempInMissingDirFails(t *testing.T) {
	if _, err := CreateTemp(filepath.Join(t.TempDir(), "missing"), "x-*"); err == nil {
		t.Fatal("expected an error for a directory that does not exist")
	}
}

func TestChmod(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	if err := MkdirAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Errorf("mode = %o, want 700", got)
	}
	if err := Chmod(filepath.Join(dir, "missing"), 0o700); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Chmod of a missing path = %v, want fs.ErrNotExist", err)
	}
}

func TestOpenAppend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out")
	for _, line := range []string{"one\n", "two\n"} {
		f, err := OpenAppend(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(line); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "one\ntwo\n" {
		t.Errorf("content = %q, want both lines in order", data)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("mode = %o, want 600", got)
	}
	if _, err := OpenAppend(filepath.Join(path, "below-a-file")); err == nil {
		t.Error("OpenAppend below a regular file succeeded")
	}
}
