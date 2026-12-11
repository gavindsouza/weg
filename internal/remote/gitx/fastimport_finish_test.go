package gitx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/run"
)

func gitEnv(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	out, err := realGit(t, dir, "", env, args...)
	if exit, ok := errors.AsType[*run.ExitError](err); ok {
		t.Fatalf("git %v: %v\n%s", args, err, exit.Stderr)
	} else if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

// revOf returns the commit rev names in dir, or "" when it names none.
func revOf(t *testing.T, dir, rev string) string {
	t.Helper()
	out, err := realGit(t, dir, "", nil, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// treeFiles lists the work tree at top outside .git: each file with its
// bytes, each directory with a trailing slash.
func treeFiles(t *testing.T, top string) map[string]string {
	t.Helper()
	files := map[string]string{}
	tree := os.DirFS(top)
	err := fs.WalkDir(tree, ".", func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || path == ".":
			return err
		case path == ".git":
			return fs.SkipDir
		case d.IsDir():
			files[path+"/"] = ""
		default:
			data, err := fs.ReadFile(tree, path)
			files[path] = string(data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// startRepo returns a repository with one commit when born, or none, and
// the commit.
func startRepo(t *testing.T, born bool) (string, string) {
	t.Helper()
	dir := gitRepo(t)
	if born {
		gitOut(t, dir, "commit", "-q", "--allow-empty", "-m", "root")
	}
	return dir, revOf(t, dir, "HEAD")
}
