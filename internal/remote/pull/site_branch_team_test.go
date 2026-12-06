package pull

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// team is an export whose site branch and working branch (as main) are
// shared through a bare repository, as a team shares them through its git
// remote.
type team struct {
	*scenario
	remote string // the bare repository
}

// shareExport clones a site with one Server Script, Calc, and sends the
// export's working branch and site branch to a new bare repository, the
// export's origin.
func shareExport(t *testing.T) *team {
	t.Helper()
	sc := cloneScripts(t, nil, "Calc")
	bare := filepath.Join(t.TempDir(), "team.git")
	gitRun(t, t.TempDir(), "init", "-q", "--bare", bare)
	sc.git("remote", "add", "origin", bare)
	sc.git("push", "-q", "origin", "HEAD:refs/heads/main", siteBranch)
	return &team{scenario: sc, remote: bare}
}

// teammate clones the team's repository into a new directory, on main, and
// gives it the export's credentials file, which git does not carry.
func (tm *team) teammate() *scenario {
	tm.t.Helper()
	dir := filepath.Join(tm.t.TempDir(), "mate")
	gitRun(tm.t, tm.t.TempDir(), "clone", "-q", "-b", "main", tm.remote, dir)
	creds, err := os.ReadFile(filepath.Join(tm.dir, ".weg", "credentials.toml"))
	if err != nil {
		tm.t.Fatal(err)
	}
	// The copy goes through a root confined to the teammate's export.
	root, err := os.OpenRoot(dir)
	if err != nil {
		tm.t.Fatal(err)
	}
	defer func() { _ = root.Close() }() // WriteFile reports its own errors
	if err := root.WriteFile(filepath.Join(".weg", "credentials.toml"), creds, 0o600); err != nil {
		tm.t.Fatal(err)
	}
	return &scenario{t: tm.t, site: tm.site, dir: dir}
}

// advanceRemote has a teammate move the site branch on the team's
// repository by one commit.
func (tm *team) advanceRemote() string {
	tm.t.Helper()
	mate := tm.teammate()
	mate.git("switch", "-q", "-c", siteBranch, "origin/"+siteBranch)
	mate.write(otherPath, "{}\n")
	mate.git("add", otherPath)
	mate.git("commit", "-q", "-m", "chore(sync): a teammate's pull")
	mate.git("push", "-q", "origin", siteBranch)
	return mate.git("rev-parse", "HEAD")
}

// clearRequests forgets the requests the site has seen.
func (s *scenarioSite) clearRequests() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = nil
}

// A pull refuses, with exit 3 and site_branch_behind, while the team's copy
// of the site branch has commits the export's lacks: replaying the site on
// top of a stale branch would fork the team's history. It refuses before
// it asks the site anything and changes nothing; the hint says how to
// bring the branch up to date, or to merge it when the two diverged.
func TestPullRefusesSiteBranchBehindRemote(t *testing.T) {
	for _, diverged := range []bool{false, true} {
		t.Run(map[bool]string{false: "behind", true: "diverged"}[diverged], func(t *testing.T) {
			tm := shareExport(t)
			tm.advanceRemote()
			if diverged {
				// The export's own pull moves its site branch past the
				// commit both copies share.
				tm.editOnSite("x = 2")
				if _, err := tm.pull(PullOptions{}); err != nil {
					t.Fatalf("pull before the fetch: %v", err)
				}
			}
			tm.git("fetch", "-q", "origin")
			tm.editOnSite("x = 3")
			before := tm.fullSnapshot("before")
			tm.site.clearRequests()

			_, err := tm.pull(PullOptions{})
			ce := requireRefused(t, err, "site_branch_behind")
			t.Logf("refusal: %s (hint: %s)", ce.Message, ce.Hint)
			if reqs := tm.site.requests(); len(reqs) != 0 {
				t.Errorf("the refused pull sent %d requests to the site: %q", len(reqs), reqs)
			}
			t.Logf("HTTP requests during the refused pull: %d", len(tm.site.requests()))
			wantHint := "git fetch origin " + siteBranch + ":" + siteBranch
			if diverged {
				wantHint = "git merge origin/" + siteBranch
			}
			if !strings.Contains(ce.Hint, wantHint) {
				t.Errorf("hint %q does not say %q", ce.Hint, wantHint)
			}
			requireSameState(t, before, tm.fullSnapshot("after"))
		})
	}
}

// A teammate's fresh clone of the team's repository has the site branch
// only as origin/weg/site/<name>. Its first pull starts the site branch
// there, not at HEAD, which holds the team's local work on main; creates
// the local branch at the pull's tip and merges it into main.
func TestPullStartsSiteBranchFromTeamRemote(t *testing.T) {
	tm := shareExport(t)
	shared := tm.git("rev-parse", siteBranch)
	tm.write("notes.txt", "local work\n")
	tm.git("add", "notes.txt")
	tm.git("commit", "-q", "-m", "docs: notes")
	tm.git("push", "-q", "origin", "HEAD:refs/heads/main")
	main := tm.git("rev-parse", "HEAD")
	mate := tm.teammate()
	if out := mate.git("for-each-ref", siteRefName); out != "" {
		t.Fatalf("the fresh clone already has %s:\n%s", siteBranch, out)
	}
	tm.editOnSite("x = 2")

	if _, err := mate.pull(PullOptions{}); err != nil {
		t.Fatalf("teammate's pull: %v", err)
	}
	tip := mate.git("rev-parse", siteBranch)
	if start := mate.git("rev-parse", tip+"~2"); start != shared {
		t.Errorf("the site branch starts at %s, want the team's %s", start, shared)
	}
	if parents := mate.git("rev-parse", "HEAD^1", "HEAD^2"); parents != main+"\n"+tip {
		t.Errorf("HEAD's parents are\n%s\nwant main %s and the site tip %s", parents, main, tip)
	}
	if !strings.Contains(mate.read(calcPath), `"x = 2"`) {
		t.Errorf("the site's edit is missing from %s", calcPath)
	}
	if mate.read("notes.txt") != "local work\n" {
		t.Error("the team's local work is gone")
	}
}
