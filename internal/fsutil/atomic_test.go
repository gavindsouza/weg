package fsutil

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func assertNoTemp(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("leftover temp file %s", e.Name())
		}
	}
}

func TestAtomicWriteConcurrent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shared.txt")
	const n = 20
	want := map[string]bool{}
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := range n {
		content := fmt.Sprintf("writer %d\n", i)
		want[content] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- AtomicWrite(path, []byte(content), 0o644)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("AtomicWrite failed: %v", err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !want[string(got)] {
		t.Errorf("final content %q is not one writer's bytes", got)
	}
	assertNoTemp(t, dir)
}

func TestAtomicWriteKeepsPermissions(t *testing.T) {
	for _, perm := range []os.FileMode{0o600, 0o640, 0o755} {
		path := filepath.Join(t.TempDir(), "f")
		if err := AtomicWrite(path, []byte("x"), perm); err != nil {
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

func TestAtomicWriteFailsWithoutLeftovers(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWrite(filepath.Join(blocker, "sub", "f"), []byte("x"), 0o644); err == nil {
		t.Fatal("expected an error writing below a regular file")
	}
	// The target is a directory, so the rename fails after the temp file exists.
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWrite(target, []byte("x"), 0o644); err == nil {
		t.Fatal("expected an error renaming over a directory")
	}
	assertNoTemp(t, dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("directory holds %d entries, want 2", len(entries))
	}
}

func TestAtomicWrite(t *testing.T) {
	tmpDir := t.TempDir()

	t.Run("writes new file", func(t *testing.T) {
		path := filepath.Join(tmpDir, "new-file.txt")
		content := []byte("hello world")

		err := AtomicWrite(path, content, 0o644)
		if err != nil {
			t.Fatalf("AtomicWrite failed: %v", err)
		}

		// Verify content
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("failed to read file: %v", err)
		}
		if string(data) != string(content) {
			t.Errorf("content mismatch: got %q, want %q", data, content)
		}

		// Verify no temp file left behind
		assertNoTemp(t, tmpDir)
	})

	t.Run("overwrites existing file", func(t *testing.T) {
		path := filepath.Join(tmpDir, "existing-file.txt")

		// Create initial file
		if err := os.WriteFile(path, []byte("old content"), 0o644); err != nil {
			t.Fatalf("failed to create initial file: %v", err)
		}

		// Overwrite with atomic write
		newContent := []byte("new content")
		err := AtomicWrite(path, newContent, 0o644)
		if err != nil {
			t.Fatalf("AtomicWrite failed: %v", err)
		}

		// Verify new content
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("failed to read file: %v", err)
		}
		if string(data) != string(newContent) {
			t.Errorf("content mismatch: got %q, want %q", data, newContent)
		}
	})

	t.Run("creates parent directories", func(t *testing.T) {
		path := filepath.Join(tmpDir, "nested", "dir", "file.txt")
		content := []byte("nested content")

		err := AtomicWrite(path, content, 0o644)
		if err != nil {
			t.Fatalf("AtomicWrite failed: %v", err)
		}

		// Verify content
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("failed to read file: %v", err)
		}
		if string(data) != string(content) {
			t.Errorf("content mismatch: got %q, want %q", data, content)
		}
	})

	t.Run("sets correct permissions", func(t *testing.T) {
		path := filepath.Join(tmpDir, "perms-file.txt")
		content := []byte("content")

		err := AtomicWrite(path, content, 0o600)
		if err != nil {
			t.Fatalf("AtomicWrite failed: %v", err)
		}

		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("failed to stat file: %v", err)
		}

		// Check permissions (masking with 0o777 to ignore OS-specific bits)
		if info.Mode().Perm()&0o777 != 0o600 {
			t.Errorf("permission mismatch: got %o, want %o", info.Mode().Perm(), 0o600)
		}
	})
}

func TestAtomicWriteString(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "string-file.txt")
	content := "string content"

	err := AtomicWriteString(path, content, 0o644)
	if err != nil {
		t.Fatalf("AtomicWriteString failed: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read file: %v", err)
	}
	if string(data) != content {
		t.Errorf("content mismatch: got %q, want %q", data, content)
	}
}

func TestSafeWrite(t *testing.T) {
	tmpDir := t.TempDir()

	t.Run("creates backup of existing file", func(t *testing.T) {
		path := filepath.Join(tmpDir, "safe-file.txt")
		backupPath := path + ".bak"

		// Create initial file
		oldContent := []byte("old content")
		if err := os.WriteFile(path, oldContent, 0o644); err != nil {
			t.Fatalf("failed to create initial file: %v", err)
		}

		// Safe write with new content
		newContent := []byte("new content")
		err := SafeWrite(path, newContent, 0o644)
		if err != nil {
			t.Fatalf("SafeWrite failed: %v", err)
		}

		// Verify new content
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("failed to read file: %v", err)
		}
		if string(data) != string(newContent) {
			t.Errorf("content mismatch: got %q, want %q", data, newContent)
		}

		// Verify backup exists with old content
		backupData, err := os.ReadFile(backupPath)
		if err != nil {
			t.Fatalf("failed to read backup: %v", err)
		}
		if string(backupData) != string(oldContent) {
			t.Errorf("backup content mismatch: got %q, want %q", backupData, oldContent)
		}
	})

	t.Run("works without existing file", func(t *testing.T) {
		path := filepath.Join(tmpDir, "new-safe-file.txt")
		content := []byte("content")

		err := SafeWrite(path, content, 0o644)
		if err != nil {
			t.Fatalf("SafeWrite failed: %v", err)
		}

		// Verify content
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("failed to read file: %v", err)
		}
		if string(data) != string(content) {
			t.Errorf("content mismatch: got %q, want %q", data, content)
		}

		// Verify no backup created
		if _, err := os.Stat(path + ".bak"); !os.IsNotExist(err) {
			t.Error("backup should not exist for new file")
		}
	})
}
