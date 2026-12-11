package scaffold

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

func TestWriteCreatesFilesAndDirectories(t *testing.T) {
	dir := t.TempDir()
	files, err := App(appData(16), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f.Path))
		got, err := os.ReadFile(p)
		if err != nil || string(got) != string(f.Data) {
			t.Errorf("%s: %v", f.Path, err)
		}
		if info, _ := os.Stat(p); info.Mode().Perm() != 0o644 {
			t.Errorf("%s mode %v", f.Path, info.Mode().Perm())
		}
	}
}

func TestWriteRefusesAnExistingFileAndWritesNothing(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "my_app", "hooks.py")
	if err := os.MkdirAll(filepath.Dir(existing), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := App(appData(16), true)
	if err != nil {
		t.Fatal(err)
	}
	err = Write(dir, files)
	var e *errs.Error
	if !errors.As(err, &e) || e.Exit != errs.ExitUsage {
		t.Fatalf("err = %v; want a usage error", err)
	}
	if want := "my_app/hooks.py"; !contains(err.Error(), want) {
		t.Errorf("error %q does not name %s", err, want)
	}
	if got, _ := os.ReadFile(existing); string(got) != "mine" {
		t.Errorf("existing file changed: %q", got)
	}
	var seen []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, _ error) error {
		if !d.IsDir() {
			seen = append(seen, p)
		}
		return nil
	})
	if len(seen) != 1 {
		t.Errorf("files after a refused write: %v", seen)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
