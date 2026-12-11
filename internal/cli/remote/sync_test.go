package remote

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

func TestNewCmdSyncParsesFlags(t *testing.T) {
	t.Parallel()
	f, _, _ := testFactory(envOf(nil))
	var got *SyncOptions
	runF := func(o *SyncOptions) error { got = o; return nil }
	if err := execute(t, NewCmdSync(f, runF), "--dry-run", "--allow-delete", "--force", "--json"); err != nil {
		t.Fatal(err)
	}
	if !got.DryRun || !got.AllowDelete || !got.Force || !got.Output.JSON {
		t.Errorf("options %+v, want every flag set", *got)
	}
	if got.IO != f.IOStreams || got.Runner != f.Runner || got.Getenv == nil || got.Chatter == nil {
		t.Errorf("options do not carry the Factory's streams, runner, environment and chatter: %+v", *got)
	}
	for _, gone := range [][]string{{"-m", "msg"}, {"--message=msg"}} {
		if err := execute(t, NewCmdSync(f, runF), gone...); err == nil {
			t.Errorf("sync %q parsed; the flag is gone", gone)
		}
	}
}

// snapshot is the export's repository state: every ref, the index and the
// work tree's status.
func (e *fixture) snapshot() string {
	e.t.Helper()
	return e.git("for-each-ref", "--format=%(refname) %(objectname)") + "\n" +
		e.git("status", "--porcelain", "--untracked-files=all")
}

// An edit committed and then synced reaches the site, and the site's
// change reaches the file: the pull merges the site's change, the push
// sends the local one, and afterwards the site branch holds what HEAD
// does. Only the result is on stdout; the progress is on stderr.
func TestCommitThenSyncReachesTheSite(t *testing.T) {
	e := cloneScripts(t, "calc", "Greet")
	e.site.Set("Server Script", "calc", "script", "x = 3")
	e.write(map[string]string{greetCode: "greet = 2\n"}, "edit greet")

	stdout, stderr, err := e.run("sync")
	if err != nil {
		t.Fatalf("sync: %v\nstderr:\n%s", err, stderr)
	}
	if doc, _ := e.site.Get("Server Script", "Greet"); doc["script"] != "greet = 2\n" {
		t.Errorf("the site's Greet script %q, want the local edit", doc["script"])
	}
	if got := readFile(t, filepath.Join(e.dir, calcCode)); strings.TrimSpace(got) != "x = 3" {
		t.Errorf("calc.py %q, want the site's edit", got)
	}
	if got := e.git("diff", "--name-only", siteBranch, "HEAD", "--", "."); got != "" {
		t.Errorf("the site branch and HEAD differ after the sync: %q", got)
	}
	if got := e.sent(); !slices.Equal(got, []string{"PUT Server Script/Greet"}) {
		t.Errorf("writes %q, want only the update of Greet", got)
	}
	if stdout != "updated Server Script Greet\n" {
		t.Errorf("stdout %q, want only the result", stdout)
	}
	for _, want := range []string{"Fetching customizations...", "Pushing 1 document to"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr %q, want %q", stderr, want)
		}
	}
	if status := e.git("status", "--porcelain"); status != "" {
		t.Errorf("status after the sync:\n%s", status)
	}
}

// A sync with an uncommitted edit stops before it pulls: nothing reaches
// the site and the repository is as it was.
func TestSyncStopsOnUncommittedEdits(t *testing.T) {
	e := cloneScripts(t, "calc", "Greet")
	e.site.Set("Server Script", "calc", "script", "x = 3")
	e.write(map[string]string{greetCode: "greet = 2\n"}, "")
	head, tip := e.refs()

	_, stderr, err := e.run("sync")
	wantRefused(t, err, errs.CodeUncommittedChanges)
	if !strings.Contains(err.Error(), "sync stops rather than overwrite uncommitted edits") ||
		!strings.Contains(err.Error(), greetCode) {
		t.Errorf("err %q, want the reason and the edited file", err)
	}
	if got := e.site.Writes()[e.base:]; len(got) != 0 {
		t.Errorf("the site received %d requests that write, want none: %+v", len(got), got)
	}
	if gotHead, gotTip := e.refs(); gotHead != head || gotTip != tip {
		t.Errorf("refs moved to %s, %s; want %s, %s", gotHead, gotTip, head, tip)
	}
	if got := readFile(t, filepath.Join(e.dir, greetCode)); got != "greet = 2\n" {
		t.Errorf("greet.py %q, want the edit kept", got)
	}
	if stderr != "" {
		t.Errorf("stderr %q, want nothing before the refusal", stderr)
	}
}

// A sync whose push would delete is refused off a terminal before the
// pull, unless --allow-delete is given.
func TestSyncRefusesADeletionOffATerminal(t *testing.T) {
	e := cloneScripts(t, "calc", "Greet")
	for _, p := range []string{calcJSON, calcCode} {
		if err := os.Remove(filepath.Join(e.dir, p)); err != nil {
			t.Fatal(err)
		}
	}
	e.commit("delete calc")
	before := e.snapshot()

	_, _, err := e.run("sync")
	wantRefused(t, err, errs.CodeNeedsConfirmation)
	if got := e.site.Writes()[e.base:]; len(got) != 0 {
		t.Errorf("the site received %d requests that write, want none", len(got))
	}
	if after := e.snapshot(); after != before {
		t.Errorf("the repository changed:\n%s\nwant:\n%s", after, before)
	}

	stdout, stderr, err := e.run("sync", "--allow-delete")
	if err != nil {
		t.Fatalf("sync --allow-delete: %v\n%s", err, stderr)
	}
	got := e.sent()
	if !slices.Equal(got, []string{"DELETE Server Script/calc"}) || stdout != "deleted Server Script calc\n" {
		t.Errorf("writes %q, stdout %q; want the delete of calc", got, stdout)
	}
}

// sync --dry-run prints the pull's plan and the push's, and changes
// nothing, here or on the site.
func TestSyncDryRun(t *testing.T) {
	e := cloneScripts(t, "calc", "Greet")
	e.site.Set("Server Script", "calc", "script", "x = 3")
	e.write(map[string]string{greetCode: "greet = 2\n"}, "edit greet")
	before := e.snapshot()

	pullPlan, stderr, err := e.run("pull", "--dry-run")
	if err != nil || !strings.Contains(pullPlan, "  server_script: calc\n") {
		t.Fatalf("pull --dry-run: %q, %v\n%s", pullPlan, err, stderr)
	}
	stdout, stderr, err := e.run("sync", "--dry-run")
	if err != nil {
		t.Fatalf("sync --dry-run: %v\n%s", err, stderr)
	}
	if want := pullPlan + "would update Server Script Greet\n"; stdout != want {
		t.Errorf("stdout %q, want the pull's plan and then the push's: %q", stdout, want)
	}
	if got := e.sent(); len(got) != 0 {
		t.Errorf("writes %q, want none", got)
	}
	if after := e.snapshot(); after != before {
		t.Errorf("the repository changed:\n%s\nwant:\n%s", after, before)
	}
	if got := readFile(t, filepath.Join(e.dir, calcCode)); strings.TrimSpace(got) != "calc = 1" {
		t.Errorf("calc.py %q, want it unchanged", got)
	}

	stdout, _, err = e.run("sync", "--dry-run", "--jq",
		`[(.pull.entities[] | select(.name == "calc") | .path), .push.planned[].name]`)
	if err != nil || stdout != "[\""+calcJSON+"\",\"Greet\"]\n" {
		t.Errorf("sync --dry-run --jq: %q, %v", stdout, err)
	}
}

// A sync that pulls but has nothing to push says so on stderr.
func TestSyncNothingToPush(t *testing.T) {
	e := cloneScripts(t, "calc")
	e.site.Set("Server Script", "calc", "script", "x = 3")
	stdout, stderr, err := e.run("sync")
	if err != nil {
		t.Fatalf("sync: %v\n%s", err, stderr)
	}
	if stdout != "" || !strings.Contains(stderr, "Nothing to push") {
		t.Errorf("stdout %q, stderr %q", stdout, stderr)
	}
	if got := readFile(t, filepath.Join(e.dir, calcCode)); strings.TrimSpace(got) != "x = 3" {
		t.Errorf("calc.py %q, want the site's edit", got)
	}
}
