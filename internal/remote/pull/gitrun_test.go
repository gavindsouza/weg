/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package pull

import (
	"os/exec"
	"strings"
	"testing"
)

// gitRun is a copy of the push tests' helper in cmd/remote.
func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	base := []string{"-c", "user.email=test@example.com", "-c", "user.name=Test"}
	cmd := exec.Command("git", append(base, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
