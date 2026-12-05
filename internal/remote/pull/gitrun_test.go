/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package pull

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/run"
)

// gitRun is a copy of the push tests' helper in cmd/remote. It returns
// git's standard output and standard error together, trimmed.
func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	base := []string{"-c", "user.email=test@example.com", "-c", "user.name=Test"}
	var out bytes.Buffer
	err := run.Exec{}.Run(t.Context(), run.Cmd{
		Name:   "git",
		Args:   append(base, args...),
		Dir:    dir,
		Stdout: &out,
		Stderr: &out,
	})
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out.Bytes())
	}
	return strings.TrimSpace(out.String())
}
