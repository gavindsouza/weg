package pull

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	remote "github.com/gavindsouza/weg/internal/remote/site"
)

// The scenario export's site branch: the clone names the site after the
// export's directory, "site".
const (
	siteBranch  = "weg/site/site"
	siteRefName = "refs/heads/" + siteBranch
	calcPath    = "projects/server_script/calc.json"
	otherPath   = "projects/server_script/other.json"
	// calcCode and otherCode are the sibling files of their scripts.
	calcCode  = "projects/server_script/calc.py"
	otherCode = "projects/server_script/other.py"
)

// scriptDoc is a Server Script in the Projects module as the site holds it.
func scriptDoc(name, script string) map[string]any {
	return map[string]any{
		"doctype": "Server Script", "name": name, "module": "Projects",
		"script_type": "API", "api_method": strings.ToLower(name), "script": script,
		"owner": "carol@example.com", "creation": "2025-03-01 08:00:00.000000",
		"modified": "2025-03-01 08:00:00.000000",
	}
}

// cloneScripts clones a site holding a Server Script per name, each with
// the script "x = 1", and the extra documents keyed "<doctype>/<name>".
func cloneScripts(t *testing.T, extra map[string]map[string]any, names ...string) *scenario {
	t.Helper()
	sc := newScenario(t)
	sc.site.users = map[string]string{"bob@example.com": "Bob"}
	for _, name := range names {
		sc.site.docs["Server Script/"+name] = scriptDoc(name, "x = 1")
	}
	for key, doc := range extra {
		sc.site.docs[key] = doc
	}
	if err := sc.clone(CloneOptions{}); err != nil {
		t.Fatalf("clone: %v", err)
	}
	return sc
}

// editOnSite has Bob change the Calc Server Script's script on the site
// now, to to, with the Version Frappe records for it.
func (sc *scenario) editOnSite(to string) {
	sc.t.Helper()
	const name = "Calc"
	from, _ := sc.site.docs["Server Script/"+name]["script"].(string)
	berlin, err := time.LoadLocation(sc.site.timeZone)
	if err != nil {
		sc.t.Fatal(err)
	}
	sc.site.docs["Server Script/"+name] = scriptDoc(name, to)
	sc.site.versions = append(sc.site.versions, remote.VersionRecord{
		Name: "v-" + name + "-" + strings.ReplaceAll(to, " ", ""), RefDoctype: "Server Script", Docname: name,
		Owner: "bob@example.com", Creation: time.Now().In(berlin).Format("2006-01-02 15:04:05.000000"),
		Data: `{"changed":[["script",` + quoteJSON(from) + `,` + quoteJSON(to) + `]]}`,
	})
}

func quoteJSON(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }

// git runs git in the export and returns its trimmed output.
func (sc *scenario) git(args ...string) string {
	sc.t.Helper()
	return gitRun(sc.t, sc.dir, args...)
}

// read returns the export file at the slash path rel.
func (sc *scenario) read(rel string) string {
	sc.t.Helper()
	b, err := os.ReadFile(filepath.Join(sc.dir, filepath.FromSlash(rel)))
	if err != nil {
		sc.t.Fatal(err)
	}
	return string(b)
}

// write writes the export file at the slash path rel.
func (sc *scenario) write(rel, data string) {
	sc.t.Helper()
	full := filepath.Join(sc.dir, filepath.FromSlash(rel))
	mkdirAll(sc.t, filepath.Dir(full))
	writeFile(sc.t, full, []byte(data))
}

// noPushBaseline fails the test when .weg/last_push_commit exists: the
// site branch replaced it, and only an export made before the branch has
// one, until its first pull or push.
func (sc *scenario) noPushBaseline(after string) {
	sc.t.Helper()
	if _, err := os.Stat(filepath.Join(sc.dir, ".weg", "last_push_commit")); !errors.Is(err, os.ErrNotExist) {
		sc.t.Errorf("after %s, .weg/last_push_commit: %v; want no such file", after, err)
	}
}

// writePushBaseline makes the export look like one made before the site
// branch: no branch, and .weg/last_push_commit naming commit.
func (sc *scenario) writePushBaseline(commit string) {
	sc.t.Helper()
	sc.git("update-ref", "-d", siteRefName)
	sc.write(".weg/last_push_commit", commit+"\n")
}

// fullSnapshot is snapshot plus the commit HEAD names and every ref,
// remote-tracking ones included. It logs the commit, a hash of the index
// and the status, as the gate asks to see them.
func (sc *scenario) fullSnapshot(label string) map[string]string {
	sc.t.Helper()
	s := sc.snapshot()
	s["HEAD commit"] = sc.git("rev-parse", "HEAD")
	s["all refs"] = sc.git("for-each-ref")
	index := sc.git("ls-files", "-s")
	status := sc.git("status", "--porcelain", "--untracked-files=all")
	sc.t.Logf("%s: git rev-parse HEAD = %s", label, s["HEAD commit"])
	sc.t.Logf("%s: git ls-files -s | sha256sum = %s", label, sha256Hex(index+"\n"))
	sc.t.Logf("%s: git status --porcelain --untracked-files=all =\n%s", label, status)
	return s
}

// sha256Hex is the hex SHA-256 of s, as sha256sum prints it.
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// requireRefused fails the test unless err is a refusal (exit 3) with code.
func requireRefused(t *testing.T, err error, code string) *errs.Error {
	t.Helper()
	ce, ok := errors.AsType[*errs.Error](err)
	if !ok || ce.Code != code || errs.ExitCode(err) != errs.ExitRefused {
		t.Fatalf("error = %v, want a refusal (exit %d) with code %s", err, errs.ExitRefused, code)
	}
	return ce
}

// A history clone leaves the site branch at HEAD: everything the clone
// committed is the site's, and the branch is the only record of it.
func TestCloneCreatesSiteBranch(t *testing.T) {
	sc := cloneScripts(t, nil, "Calc")
	head := sc.git("rev-parse", "HEAD")
	if tip := sc.git("rev-parse", siteBranch); tip != head {
		t.Errorf("%s = %s, want HEAD %s", siteBranch, tip, head)
	}
	sc.noPushBaseline("the clone")
	if branch := sc.git("symbolic-ref", "--short", "HEAD"); strings.HasPrefix(branch, "weg/") {
		t.Errorf("HEAD names %s; the clone checked out the site branch instead of a branch of its own", branch)
	}
}

// A pull replays the site's edit onto the site branch and closes it with
// the reconcile commit; with no local commits the working branch
// fast-forwards to it.
func TestPullFastForwardsToSiteBranch(t *testing.T) {
	sc := cloneScripts(t, nil, "Calc")
	siteStart := sc.git("rev-parse", siteBranch)
	sc.editOnSite("x = 2")

	if _, err := sc.pull(PullOptions{}); err != nil {
		t.Fatalf("pull: %v", err)
	}
	tip := sc.git("rev-parse", siteBranch)
	authors := sc.git("log", "--reverse", "--format=%an %s", siteStart+".."+tip)
	if lines := strings.Split(authors, "\n"); len(lines) != 2 || !strings.HasPrefix(lines[0], "Bob ") ||
		lines[1] != "Weg chore(sync): reconcile to current site state" {
		t.Errorf("site branch gained:\n%s\nwant Bob's edit, then the reconcile commit", authors)
	}
	if head := sc.git("rev-parse", "HEAD"); head != tip {
		t.Errorf("HEAD = %s, want the site tip %s (a fast-forward)", head, tip)
	}
	sc.noPushBaseline("the pull")
	if got := sc.read(calcCode); got != "x = 2" {
		t.Errorf("%s does not hold the site's edit: %q", calcCode, got)
	}
}

// Committed local work survives a pull: the site branch is merged into
// the working branch, so HEAD is a merge of the local commit and the site
// tip holding both changes, and the site branch leaves only the local
// change to push.
func TestPullMergesSiteBranchIntoLocalCommits(t *testing.T) {
	sc := cloneScripts(t, nil, "Calc", "Other")
	local := "x = 9"
	sc.write(otherCode, local)
	sc.git("commit", "-q", "-am", "feat: local edit")
	localCommit := sc.git("rev-parse", "HEAD")
	sc.editOnSite("x = 2")

	if _, err := sc.pull(PullOptions{}); err != nil {
		t.Fatalf("pull: %v", err)
	}
	tip := sc.git("rev-parse", siteBranch)
	if parents := sc.git("rev-parse", "HEAD^1", "HEAD^2"); parents != localCommit+"\n"+tip {
		t.Errorf("HEAD's parents are\n%s\nwant the local commit %s and the site tip %s", parents, localCommit, tip)
	}
	if sc.read(calcCode) != "x = 2" {
		t.Errorf("the site's edit is missing from %s", calcCode)
	}
	if sc.read(otherCode) != local {
		t.Errorf("the local edit of %s is gone:\n%s", otherCode, sc.read(otherCode))
	}
	sc.noPushBaseline("the pull")
	if diff := sc.git("diff", "--name-only", tip, "HEAD"); diff != otherCode {
		t.Errorf("git diff --name-only %s HEAD = %q, want only %s", tip, diff, otherCode)
	}
}

// An uncommitted edit to a file the site changed stops the pull before
// anything changes: exit 3 with uncommitted_changes, naming the file, and
// HEAD, every ref, the index, the status, every file, site.toml and the
// push baseline exactly as they were.
func TestPullRefusesDirtyAffectedPath(t *testing.T) {
	sc := cloneScripts(t, nil, "Calc")
	sc.editOnSite("x = 3")
	sc.write(calcCode, "x = mine")
	before := sc.fullSnapshot("before")

	_, err := sc.pull(PullOptions{})
	ce := requireRefused(t, err, "uncommitted_changes")
	if !strings.Contains(ce.Message, calcCode) || ce.Hint == "" {
		t.Errorf("refusal = %q (hint %q), want it to name %s and say what to do", ce.Message, ce.Hint, calcCode)
	}
	requireSameState(t, before, sc.fullSnapshot("after"))
}

// An untracked file where the site adds a document stops the pull the
// same way.
func TestPullRefusesUntrackedFileAtAddedPath(t *testing.T) {
	sc := cloneScripts(t, nil, "Calc")
	freshPath := "projects/server_script/fresh.json"
	sc.site.docs["Server Script/Fresh"] = scriptDoc("Fresh", "y = 1")
	sc.write(freshPath, "mine\n")
	before := sc.fullSnapshot("before")

	_, err := sc.pull(PullOptions{})
	ce := requireRefused(t, err, "uncommitted_changes")
	if !strings.Contains(ce.Message, freshPath) {
		t.Errorf("refusal = %q, want it to name %s", ce.Message, freshPath)
	}
	requireSameState(t, before, sc.fullSnapshot("after"))
}

// An uncommitted edit to a file the pull does not change does not stop
// it, and is still there, uncommitted, afterwards.
func TestPullKeepsDirtyPathItDoesNotChange(t *testing.T) {
	sc := cloneScripts(t, nil, "Calc", "Other")
	local := "x = 9"
	sc.write(otherCode, local)
	sc.editOnSite("x = 2")

	if _, err := sc.pull(PullOptions{}); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if sc.read(calcCode) != "x = 2" {
		t.Errorf("the site's edit is missing from %s", calcCode)
	}
	if sc.read(otherCode) != local {
		t.Errorf("the uncommitted edit of %s is gone", otherCode)
	}
	if st := sc.git("status", "--porcelain", "--", otherCode); st != "M "+otherCode {
		t.Errorf("status of %s = %q, want it still modified and uncommitted", otherCode, st)
	}
}

// An export made before the site branch existed has none. Its first pull
// starts the site branch at the push baseline when that is an ancestor of
// HEAD, so local commits since stay local work and a document gone from
// the site is removed; without a push baseline it starts at HEAD and, with
// local work unknown, keeps such a document.
func TestPullMigratesExportWithoutSiteBranch(t *testing.T) {
	for _, withBaseline := range []bool{true, false} {
		t.Run(map[bool]string{true: "baseline", false: "no baseline"}[withBaseline], func(t *testing.T) {
			// Gone is in Custom, a module whose files a 404 removes once
			// local work is known.
			gone := scriptDoc("Gone", "x = 1")
			gone["module"] = "Custom"
			sc := cloneScripts(t, map[string]map[string]any{"Server Script/Gone": gone}, "Calc", "Other")
			cloneHead := sc.git("rev-parse", "HEAD")
			if withBaseline {
				sc.writePushBaseline(cloneHead)
			} else {
				sc.git("update-ref", "-d", siteRefName)
			}
			sc.write(otherCode, "x = 9")
			sc.git("commit", "-q", "-am", "feat: local edit")
			localCommit := sc.git("rev-parse", "HEAD")
			sc.editOnSite("x = 2")
			delete(sc.site.docs, "Server Script/Gone")

			events := &recorder{}
			if _, err := sc.pull(PullOptions{Events: events}); err != nil {
				t.Fatalf("pull: %v", err)
			}
			t.Logf("pull warnings: %q", events.texts(EventWarn))
			tip := sc.git("rev-parse", siteBranch)
			start := sc.git("rev-parse", tip+"~2")
			gonePath := "custom/server_script/gone.json"
			goneKept := sc.git("ls-tree", "--name-only", "HEAD", "--", gonePath) != ""
			if withBaseline {
				if start != cloneHead {
					t.Errorf("the site branch starts at %s, want the push baseline %s", start, cloneHead)
				}
				if parents := sc.git("rev-parse", "HEAD^1", "HEAD^2"); parents != localCommit+"\n"+tip {
					t.Errorf("HEAD's parents are\n%s\nwant %s and %s", parents, localCommit, tip)
				}
				if goneKept {
					t.Errorf("%s is still committed; with a baseline the site's 404 removes it", gonePath)
				}
				return
			}
			if start != localCommit {
				t.Errorf("the site branch starts at %s, want HEAD %s", start, localCommit)
			}
			if head := sc.git("rev-parse", "HEAD"); head != tip {
				t.Errorf("HEAD = %s, want the site tip %s", head, tip)
			}
			if !goneKept {
				t.Errorf("%s was removed although, without a baseline, local work is unknown", gonePath)
			}
		})
	}
}

// The first pull of an export made before the site branch creates the
// branch at its push baseline and removes .weg/last_push_commit: the
// migration is one way, and the next pull starts from the branch alone.
func TestPullRemovesPushBaselineOfOldExport(t *testing.T) {
	sc := cloneScripts(t, nil, "Calc")
	cloneHead := sc.git("rev-parse", "HEAD")
	sc.writePushBaseline(cloneHead)
	sc.editOnSite("x = 2")

	if _, err := sc.pull(PullOptions{}); err != nil {
		t.Fatalf("first pull: %v", err)
	}
	sc.noPushBaseline("the first pull")
	tip := sc.git("rev-parse", "--verify", siteRefName)
	if start := sc.git("rev-parse", tip+"~2"); start != cloneHead {
		t.Errorf("the site branch starts at %s, want the push baseline %s", start, cloneHead)
	}

	sc.editOnSite("x = 3")
	if _, err := sc.pull(PullOptions{}); err != nil {
		t.Fatalf("second pull: %v", err)
	}
	if parent := sc.git("rev-parse", sc.git("rev-parse", siteBranch)+"~2"); parent != tip {
		t.Errorf("the second pull built on %s, want the branch the first one made, %s", parent, tip)
	}
	sc.noPushBaseline("the second pull")
}

// A pull that must merge into local commits is refused while anything is
// staged, even a file the pull does not change: git does not merge over a
// staged change, so the pull would otherwise move the site branch and then
// fail at the merge. Exit 3, and nothing changed.
func TestPullRefusesStagedChangesBeforeMerge(t *testing.T) {
	sc := cloneScripts(t, nil, "Calc", "Other")
	sc.write(otherCode, "x = 9")
	sc.git("commit", "-q", "-am", "feat: local edit")
	sc.write("notes.txt", "mine\n")
	sc.git("add", "notes.txt")
	sc.editOnSite("x = 2")
	before := sc.fullSnapshot("before")

	_, err := sc.pull(PullOptions{})
	ce := requireRefused(t, err, "uncommitted_changes")
	if !strings.Contains(ce.Message, "staged") || ce.Hint == "" {
		t.Errorf("refusal = %q (hint %q), want it to say staged changes block the merge and what to do", ce.Message, ce.Hint)
	}
	requireSameState(t, before, sc.fullSnapshot("after"))
}

// When the working branch lacks commits the site branch already has, as
// after a merge that was undone, the merge brings those in too, so an
// uncommitted edit to a file they changed stops the pull, although this
// window does not change it.
func TestPullRefusesDirtyPathTheSiteBranchChangedBefore(t *testing.T) {
	sc := cloneScripts(t, nil, "Calc", "Other")
	sc.write(otherCode, "x = 9")
	sc.git("commit", "-q", "-am", "feat: local edit")
	localCommit := sc.git("rev-parse", "HEAD")
	sc.editOnSite("x = 2")
	if _, err := sc.pull(PullOptions{}); err != nil {
		t.Fatalf("first pull: %v", err)
	}
	sc.git("reset", "-q", "--hard", localCommit)
	sc.write(calcCode, "x = mine")
	before := sc.fullSnapshot("before")

	_, err := sc.pull(PullOptions{})
	ce := requireRefused(t, err, "uncommitted_changes")
	if !strings.Contains(ce.Message, calcCode) {
		t.Errorf("refusal = %q, want it to name %s", ce.Message, calcCode)
	}
	requireSameState(t, before, sc.fullSnapshot("after"))
}

// An export made before the site branch whose push baseline is not a
// commit, or not an ancestor of HEAD (after an amend, a rebase or a branch
// switch), gives the site branch no known start. Starting it at HEAD would
// record unpushed local commits as the site's and the push baseline would
// then skip them, so the pull refuses with exit 3 and changes nothing.
// Creating the site branch at a commit that matches the site, as the hint
// says, lets the next pull through with the local work still to push.
func TestPullRefusesUnknownPushBaseline(t *testing.T) {
	for _, tc := range []struct {
		name     string
		baseline func(sc *scenario) string
	}{
		{"not a commit", func(*scenario) string { return "1111111111111111111111111111111111111111" }},
		{"not an ancestor", func(sc *scenario) string {
			pushed := sc.git("rev-parse", "HEAD")
			sc.write(otherCode, "x = 8")
			sc.git("commit", "-q", "--amend", "-a", "-m", "feat: local edit, amended")
			return pushed
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc := cloneScripts(t, nil, "Calc", "Other")
			cloneHead := sc.git("rev-parse", "HEAD")
			sc.git("update-ref", "-d", siteRefName)
			sc.write(otherCode, "x = 9")
			sc.git("commit", "-q", "-am", "feat: local edit")
			sc.write(".weg/last_push_commit", tc.baseline(sc)+"\n")
			sc.editOnSite("x = 2")
			before := sc.fullSnapshot("before")

			_, err := sc.pull(PullOptions{})
			ce := requireRefused(t, err, "unknown_push_baseline")
			if !strings.Contains(ce.Hint, "git branch "+siteBranch) {
				t.Errorf("hint = %q, want it to say how to start %s", ce.Hint, siteBranch)
			}
			requireSameState(t, before, sc.fullSnapshot("after"))

			sc.git("branch", siteBranch, cloneHead)
			if _, err := sc.pull(PullOptions{}); err != nil {
				t.Fatalf("pull after creating %s: %v", siteBranch, err)
			}
			if sc.read(calcCode) != "x = 2" {
				t.Errorf("the site's edit is missing from %s", calcCode)
			}
			if diff := sc.git("diff", "--name-only", siteBranch, "HEAD"); diff != otherCode {
				t.Errorf("git diff --name-only %s HEAD = %q, want the unpushed %s", siteBranch, diff, otherCode)
			}
			sc.noPushBaseline("the pull onto the branch created by hand")
		})
	}
}

// A pull run while the site branch itself is checked out refuses, with
// exit 3 and site_branch_checked_out, before it asks the site anything:
// moving the checked-out branch with update-ref would leave the index and
// work tree behind it, and the merge would then find nothing to do, so
// every pulled change would show as a staged revert. The branch tip, HEAD,
// the index and the work tree stay as they were.
func TestPullRefusesWhileSiteBranchIsCheckedOut(t *testing.T) {
	sc := cloneScripts(t, nil, "Calc")
	sc.git("switch", "-q", siteBranch)
	sc.editOnSite("x = 2")
	before := sc.fullSnapshot("before")
	sc.site.clearRequests()

	_, err := sc.pull(PullOptions{})
	ce := requireRefused(t, err, "site_branch_checked_out")
	if !strings.Contains(ce.Message, siteBranch) || !strings.Contains(ce.Hint, "git switch") {
		t.Errorf("refusal = %q (hint %q), want it to name %s and say to switch away", ce.Message, ce.Hint, siteBranch)
	}
	if reqs := sc.site.requests(); len(reqs) != 0 {
		t.Errorf("the refused pull sent %d requests to the site: %q", len(reqs), reqs)
	}
	requireSameState(t, before, sc.fullSnapshot("after"))
	if got := sc.read(calcCode); got != "x = 1" {
		t.Errorf("%s = %q, want the work tree unchanged", calcCode, got)
	}
}
