/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package pull

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/run"
)

// gitRun is a copy of the push tests' helper in internal/remote/push. It returns
// git's standard output and standard error together, trimmed.
func gitRun(tb testing.TB, dir string, args ...string) string {
	tb.Helper()
	base := []string{"-c", "user.email=test@example.com", "-c", "user.name=Test"}
	var out bytes.Buffer
	err := run.Exec{}.Run(tb.Context(), run.Cmd{
		Name:   "git",
		Args:   append(base, args...),
		Dir:    dir,
		Stdout: &out,
		Stderr: &out,
	})
	if err != nil {
		tb.Fatalf("git %v failed: %v\n%s", args, err, out.Bytes())
	}
	return strings.TrimSpace(out.String())
}

// writeFile writes a test fixture, failing the test when it cannot.
func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// mkdirAll creates a fixture directory, failing the test when it cannot.
func mkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
}

// removeAll deletes a fixture path, failing the test when it cannot.
func removeAll(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatalf("remove %s: %v", path, err)
	}
}
