package apps

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// newSourceRepo builds a repo with main, develop and tag v1 and returns its
// path and the SHAs of main, develop and v1.
func newSourceRepo(t *testing.T) (src, mainSHA, devSHA, tagSHA string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")

	src = filepath.Join(t.TempDir(), "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	commit := func(content string) {
		if err := os.WriteFile(filepath.Join(src, "f"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		git(t, src, "add", "f")
		git(t, src, "commit", "-m", content)
	}
	git(t, src, "init", "-b", "main")
	commit("a")
	git(t, src, "tag", "v1")
	commit("b")
	git(t, src, "checkout", "-b", "develop")
	commit("c")
	git(t, src, "checkout", "main")
	commit("d")
	return src, git(t, src, "rev-parse", "main"), git(t, src, "rev-parse", "develop"), git(t, src, "rev-parse", "v1^{commit}")
}

func TestCheckoutSwitchesShallowSingleBranchClone(t *testing.T) {
	src, mainSHA, devSHA, tagSHA := newSourceRepo(t)
	dst := filepath.Join(t.TempDir(), "app")
	if err := CloneRepo("file://"+src, "main", dst, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, ".git", "shallow")); err != nil {
		t.Fatalf("precondition: clone not shallow: %v", err)
	}

	if err := Checkout(dst, "develop"); err != nil {
		t.Fatalf("switch to develop: %v", err)
	}
	if b, _ := GetCurrentBranch(dst); b != "develop" {
		t.Errorf("branch = %q, want develop", b)
	}
	if got := git(t, dst, "rev-parse", "HEAD"); got != devSHA {
		t.Errorf("HEAD = %s, want %s", got, devSHA)
	}
	if got := git(t, dst, "rev-parse", "--is-shallow-repository"); got != "true" {
		t.Errorf("shallow = %s, want true", got)
	}
	if got := git(t, dst, "rev-parse", "--abbrev-ref", "@{u}"); got != "origin/develop" {
		t.Errorf("upstream = %s, want origin/develop", got)
	}

	if err := Checkout(dst, "v1"); err != nil {
		t.Fatalf("switch to tag v1: %v", err)
	}
	if got := git(t, dst, "rev-parse", "HEAD"); got != tagSHA {
		t.Errorf("HEAD = %s, want %s", got, tagSHA)
	}
	if got := git(t, dst, "rev-parse", "--is-shallow-repository"); got != "true" {
		t.Errorf("shallow after tag = %s, want true", got)
	}

	if err := Checkout(dst, "main"); err != nil {
		t.Fatalf("switch back to main: %v", err)
	}
	if got := git(t, dst, "rev-parse", "HEAD"); got != mainSHA {
		t.Errorf("HEAD = %s, want %s", got, mainSHA)
	}
}

func TestCheckoutKeepsFullCloneFull(t *testing.T) {
	src, _, devSHA, _ := newSourceRepo(t)
	full := filepath.Join(t.TempDir(), "full")
	git(t, filepath.Dir(full), "clone", "file://"+src, full)

	if err := Checkout(full, "develop"); err != nil {
		t.Fatalf("switch to develop: %v", err)
	}
	if got := git(t, full, "rev-parse", "HEAD"); got != devSHA {
		t.Errorf("HEAD = %s, want %s", got, devSHA)
	}
	if got := git(t, full, "rev-parse", "--is-shallow-repository"); got != "false" {
		t.Errorf("shallow = %s, want false", got)
	}
}

func TestCheckoutCommitSHAOfNonDefaultBranch(t *testing.T) {
	src, _, devSHA, _ := newSourceRepo(t)
	// Test origin only: let a file:// remote serve a bare SHA, as GitHub does.
	git(t, src, "config", "uploadpack.allowAnySHA1InWant", "true")
	dst := filepath.Join(t.TempDir(), "app")
	if err := CloneRepo("file://"+src, "main", dst, true); err != nil {
		t.Fatal(err)
	}

	if err := Checkout(dst, devSHA); err != nil {
		t.Fatalf("switch to commit %s: %v", devSHA, err)
	}
	if got := git(t, dst, "rev-parse", "HEAD"); got != devSHA {
		t.Errorf("HEAD = %s, want %s", got, devSHA)
	}
	if got := git(t, dst, "rev-parse", "--is-shallow-repository"); got != "true" {
		t.Errorf("shallow = %s, want true", got)
	}
}
