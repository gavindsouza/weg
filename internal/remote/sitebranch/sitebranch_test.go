/*
Copyright © 2025 Gavin <me@gavv.in>
*/

package sitebranch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

func TestNulSplit(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"a\x00b\x00", []string{"a", "b"}},
		{"a\x00\x00b", []string{"a", "b"}},
		{"only", []string{"only"}},
	}
	for _, c := range cases {
		if got := NulSplit([]byte(c.in)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("NulSplit(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestShortRef(t *testing.T) {
	if got := shortRef("refs/remotes/origin/weg/site/x"); got != "origin/weg/site/x" {
		t.Errorf("got %q", got)
	}
	if got := shortRef("origin/x"); got != "origin/x" {
		t.Errorf("got %q", got)
	}
}

func TestDirtyRefusal(t *testing.T) {
	if err := DirtyRefusal(nil, "pull"); err != nil {
		t.Fatalf("no dirty paths must not refuse: %v", err)
	}
	err := DirtyRefusal([]string{"a.json", "b.json"}, "push")
	if err == nil || !strings.Contains(err.Error(), "the push would change 2 files") ||
		!strings.Contains(err.Error(), "a.json, b.json") {
		t.Fatalf("got %v", err)
	}
	if got := errs.ExitCode(err); got != 3 {
		t.Errorf("exit code %d, want 3", got)
	}
	many := make([]string, shownPaths+4)
	for i := range many {
		many[i] = "f" + string(rune('a'+i)) + ".json"
	}
	err = DirtyRefusal(many, "pull")
	if err == nil || !strings.Contains(err.Error(), "and 4 more") {
		t.Fatalf("got %v", err)
	}
}

// gitIn runs git in dir with no global configuration and a fixed identity.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	var out strings.Builder
	err := run.Exec{}.Run(t.Context(), run.Cmd{Name: "git", Args: args, Dir: dir, Stdout: &out, Stderr: &out})
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out.String())
	}
}

func newRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
	} {
		t.Setenv(k, v)
	}
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	return dir
}

func commitFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", name)
	gitIn(t, dir, "commit", "-q", "-m", "add "+name)
}

func siteConfig(name string) *site.SiteConfig {
	c := &site.SiteConfig{}
	c.Site.Name = name
	return c
}

func TestNameUsesLastElementOfSiteName(t *testing.T) {
	dir := newRepo(t)
	git := gitx.New(run.Exec{})
	ref, err := Name(context.Background(), git, dir, siteConfig("some/dir/My Site"))
	if err != nil {
		t.Fatal(err)
	}
	if ref.Branch != "weg/site/my_site" || ref.Ref != "refs/heads/weg/site/my_site" {
		t.Errorf("got %+v", ref)
	}
	if ref.Exists || ref.Start != "" {
		t.Errorf("a fresh name must not claim a start: %+v", ref)
	}
}

func TestNameWithoutSiteNameUsesDirectory(t *testing.T) {
	dir := newRepo(t)
	git := gitx.New(run.Exec{})
	ref, err := Name(context.Background(), git, dir, siteConfig(""))
	if err != nil {
		t.Fatal(err)
	}
	want := "weg/site/" + strings.ToLower(filepath.Base(dir))
	if ref.Branch != want {
		t.Errorf("branch %q, want %q", ref.Branch, want)
	}
}

func TestMergeFastForwardsAndReportsConflicts(t *testing.T) {
	dir := newRepo(t)
	git := gitx.New(run.Exec{})
	ctx := context.Background()
	commitFile(t, dir, "a.txt", "one\n")
	gitIn(t, dir, "branch", "weg/site/s")
	gitIn(t, dir, "switch", "-q", "weg/site/s")
	commitFile(t, dir, "b.txt", "site\n")
	gitIn(t, dir, "switch", "-q", "main")

	ref := Ref{Branch: "weg/site/s", Ref: "refs/heads/weg/site/s"}
	if err := Merge(ctx, git, dir, ref); err != nil {
		t.Fatalf("fast-forward merge: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); err != nil {
		t.Errorf("the merge did not bring b.txt: %v", err)
	}

	// Both sides change a.txt: the merge conflicts and says so.
	gitIn(t, dir, "switch", "-q", "weg/site/s")
	commitFile(t, dir, "a.txt", "site edit\n")
	gitIn(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "a.txt", "local edit\n")
	err := Merge(ctx, git, dir, ref)
	if err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("want a conflict error, got %v", err)
	}
}

// Open refuses, with exit 3 and site_branch_checked_out, while HEAD names
// the site branch: a pull or push moves that branch with update-ref, which
// would leave the index and work tree behind it. A HEAD detached at the
// branch's commit has no branch checked out, so Open lets it through.
func TestOpenRefusesCheckedOutSiteBranch(t *testing.T) {
	dir := newRepo(t)
	git := gitx.New(run.Exec{})
	ctx := context.Background()
	commitFile(t, dir, "a.txt", "one\n")
	gitIn(t, dir, "branch", "weg/site/s")

	gitIn(t, dir, "switch", "-q", "weg/site/s")
	for _, op := range []string{"pull", "push"} {
		_, err := Open(ctx, git, dir, siteConfig("s"), op)
		e, ok := errors.AsType[*errs.Error](err)
		if !ok || e.Code != "site_branch_checked_out" || errs.ExitCode(err) != 3 {
			t.Fatalf("%s: got %v, want a refusal with site_branch_checked_out and exit 3", op, err)
		}
		if !strings.Contains(e.Message, "weg/site/s") || !strings.Contains(e.Hint, "git switch") ||
			!strings.Contains(e.Hint, op+" again") {
			t.Errorf("%s: refusal = %q (hint %q)", op, e.Message, e.Hint)
		}
	}

	gitIn(t, dir, "switch", "-q", "--detach", "weg/site/s")
	ref, err := Open(ctx, git, dir, siteConfig("s"), "pull")
	if err != nil {
		t.Fatalf("a HEAD detached at the site branch's commit must not be refused: %v", err)
	}
	if !ref.Exists {
		t.Errorf("got %+v, want the existing site branch", ref)
	}
}
