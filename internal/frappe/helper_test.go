package frappe

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestInstallHelper(t *testing.T) {
	cache := t.TempDir()
	path, err := InstallHelper(cache)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	if filepath.Base(path) != "weg_helper.py" || filepath.Dir(filepath.Dir(dir)) != filepath.Join(cache, "weg") ||
		len(filepath.Base(dir)) != 16 {
		t.Errorf("installed at %s", path)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Errorf("the helper's directory holds %v, want only the helper", entries)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, helperSource) {
		t.Fatalf("installed bytes differ from the embedded helper: %v", err)
	}
}

func TestInstallHelperReusesAnIdenticalFile(t *testing.T) {
	cache := t.TempDir()
	path, err := InstallHelper(cache)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	again, err := InstallHelper(cache)
	if err != nil || again != path {
		t.Errorf("second install = %s, %v; want the same path", again, err)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(info, after) {
		t.Errorf("an identical helper was rewritten")
	}
}

func TestInstallHelperRewritesAChangedFile(t *testing.T) {
	cache := t.TempDir()
	path, err := InstallHelper(cache)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "tampered\n", 0o600)
	if _, err := InstallHelper(cache); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, helperSource) {
		t.Errorf("a changed helper was not rewritten")
	}
}

// The user cache is XDG_CACHE_HOME on Linux and ~/Library/Caches on
// macOS, which ignores XDG_CACHE_HOME; both are pointed into the test.
func TestInstallHelperDefaultsToTheUserCache(t *testing.T) {
	home, cache := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", cache)
	if runtime.GOOS == "darwin" {
		cache = filepath.Join(home, "Library", "Caches")
	}
	path, err := InstallHelper("")
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(cache, path); err != nil || filepath.IsAbs(rel) || rel[:4] != "weg/" {
		t.Errorf("installed at %s, want under %s", path, cache)
	}
}
