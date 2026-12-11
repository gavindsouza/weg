package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSymlinkCreatesAndReplaces(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "a", "link")
	if err := Symlink("/first", link); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != "/first" {
		t.Fatalf("link = %q, %v", got, err)
	}
	if err := Symlink("/second", link); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != "/second" {
		t.Fatalf("replaced link = %q, %v", got, err)
	}
	entries, err := os.ReadDir(filepath.Dir(link))
	if err != nil || len(entries) != 1 {
		t.Errorf("directory holds %v, %v; want only the link", entries, err)
	}
}

func TestSymlinkReplacesAFile(t *testing.T) {
	link := filepath.Join(t.TempDir(), "link")
	if err := os.WriteFile(link, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Symlink("/target", link); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != "/target" {
		t.Errorf("link = %q, %v", got, err)
	}
}

func TestSymlinkLeavesADirectory(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "app")
	if err := os.MkdirAll(filepath.Join(link, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Symlink("/target", link); err == nil {
		t.Fatal("Symlink over a directory succeeded")
	}
	if !DirExists(filepath.Join(link, "inside")) {
		t.Error("the directory was changed")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Errorf("directory holds %v, %v; want the temporary link removed", entries, err)
	}
}
