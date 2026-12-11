package push

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/progress"
	"github.com/gavindsouza/weg/internal/remote/pull"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/remote/site/sitetest"
	"github.com/gavindsouza/weg/internal/run"
)

// The scenarios of a push recording what it wrote: each runs a clone of a
// fake site through a push and checks the site's request log, what the
// site holds, the site branch's new tip and HEAD.

// tip is the site branch's tip.
func (sc *scenario) tip() string {
	sc.t.Helper()
	return sc.git("rev-parse", siteBranch)
}

// rel is the export path p relative to the top of the work tree.
func (f *fixture) rel(p string) string {
	f.t.Helper()
	r, err := filepath.Rel(f.root, filepath.Join(f.dir, p))
	if err != nil {
		f.t.Fatal(err)
	}
	return filepath.ToSlash(r)
}

// has reports whether the commit rev holds the export file p.
func (f *fixture) has(rev, p string) bool {
	f.t.Helper()
	c := run.Cmd{Name: "git", Args: []string{"cat-file", "-e", rev + ":" + f.rel(p)}, Dir: f.root}
	return run.Exec{}.Run(f.t.Context(), c) == nil
}

// show returns the export file p at the commit rev.
func (f *fixture) show(rev, p string) string {
	f.t.Helper()
	return f.git("show", rev+":"+f.rel(p))
}

// diffNames lists the files of the work tree that differ between two
// commits, below the export when export is set.
func (f *fixture) diffNames(from, to string, export bool) []string {
	f.t.Helper()
	args := []string{"diff", "--name-only", from, to}
	if export {
		args = append(args, "--", f.rel("."))
	}
	return strings.Fields(f.git(args...))
}

// wantRecordMerge checks that HEAD is the merge of the site branch's tip
// into the commit head, and that the work tree is clean.
func (sc *scenario) wantRecordMerge(head string) {
	sc.t.Helper()
	parents := strings.Fields(sc.git("log", "-1", "--format=%P", "HEAD"))
	if tip := sc.tip(); !slices.Equal(parents, []string{head, tip}) {
		sc.t.Errorf("HEAD's parents %q, want the merge of the site branch %s into %s", parents, tip, head)
	}
	if status := sc.git("status", "--porcelain"); status != "" {
		sc.t.Errorf("status after the push:\n%s", status)
	}
}

// rerun resets the site's request log baseline and pushes again.
func (sc *scenario) rerun(opts Options) (*Result, error) {
	sc.t.Helper()
	sc.baseWrites = len(sc.site.Writes())
	return sc.push(opts)
}

// threeScripts clones a site with the Server Scripts A, B and C and
// commits an edit of each.
func threeScripts(t *testing.T) *scenario {
	t.Helper()
	sc := cloneSite(t, func(s *sitetest.Site) {
		for _, name := range []string{"A", "B", "C"} {
			seedScript(s, name)
		}
	})
	sc.write(map[string]string{
		"projects/server_script/a.py": "A = 2\n", "projects/server_script/b.py": "B = 2\n",
		"projects/server_script/c.py": "C = 2\n",
	})
	sc.commit("edit A, B and C")
	return sc
}

// 1. A push that only deletes works: the site gets only the delete, and
// the site branch and HEAD lose the document's files. A rerun sends
// nothing.
func TestScenario1DeletionOnlyPush(t *testing.T) {
	sc := cloneSite(t, nil)
	sc.remove(calcJSON, calcCode)
	sc.commit("delete calc")
	head, before := sc.refs()

	res := sc.mustPush(Options{AllowDelete: true})
	if got := sc.sent(); !slices.Equal(got, []string{"DELETE Server Script/calc"}) {
		t.Errorf("writes %q, want only the delete of calc", got)
	}
	if _, ok := sc.site.Get("Server Script", "calc"); ok {
		t.Errorf("the site still has calc")
	}
	tip := sc.tip()
	if tip == before || sc.git("rev-parse", tip+"^") != before {
		t.Errorf("site branch %s, want one commit on %s", tip, before)
	}
	if sc.has(tip, calcJSON) || sc.has(tip, calcCode) {
		t.Errorf("the site branch still holds calc's files")
	}
	if res.SiteTip != tip {
		t.Errorf("result site tip %q, want %q", res.SiteTip, tip)
	}
	sc.wantRecordMerge(head)

	head, tip = sc.refs()
	res, err := sc.rerun(Options{AllowDelete: true})
	if err != nil || len(res.Written)+len(res.Skipped) != 0 {
		t.Fatalf("rerun: %+v, %v; want nothing pushed", res, err)
	}
	sc.wantNoWrites()
	if gotHead, gotTip := sc.refs(); gotHead != head || gotTip != tip {
		t.Errorf("the rerun moved HEAD or the site branch")
	}
}

// 2. A row deletion the person declines holds its change back and leaves
// the site branch as it was; a confirmed one is sent and the site branch
// loses the row. For a rows type the row is its own document and is
// deleted; for a Flow Agent the update drops it.
func TestScenario2RowDeletions(t *testing.T) {
	t.Run("custom field row", func(t *testing.T) {
		sc := cloneSiteExcluding(t, pushExcludesWithout("custom_field"), func(s *sitetest.Site) {
			s.Seed("DocType", "Note", map[string]any{"module": "Projects"})
			for _, f := range []string{"isbn", "pages"} {
				s.Seed("Custom Field", "Note-"+f, map[string]any{
					"dt": "Note", "fieldname": f, "label": f, "fieldtype": "Data", "is_system_generated": 0,
				})
			}
		})
		file := export.FilePath(site.EntityCustomField, "Note", "Projects")
		sc.editJSON(file, func(doc map[string]any) {
			rows, _ := rowMaps(doc["custom_fields"])
			doc["custom_fields"] = []any{rows[0]}
		})
		sc.commit("drop the pages field")
		head, before := sc.refs()

		res := sc.mustPush(Options{Confirm: func(string) (bool, error) { return false, nil }})
		if got := itemNames(res.Declined); !slices.Equal(got, []string{"Custom Field Note-pages"}) {
			t.Errorf("declined %q", got)
		}
		sc.wantNoWrites()
		if gotHead, tip := sc.refs(); gotHead != head || tip != before {
			t.Errorf("a declined deletion moved HEAD or the site branch")
		}
		if !strings.Contains(sc.show(before, file), "Note-pages") {
			t.Errorf("the site branch lost the declined row")
		}

		sc.mustPush(Options{Confirm: func(string) (bool, error) { return true, nil }})
		if got := sc.sent(); !slices.Equal(got, []string{"DELETE Custom Field/Note-pages"}) {
			t.Errorf("writes %q, want the delete of the row", got)
		}
		recorded := sc.show(sc.tip(), file)
		if strings.Contains(recorded, "Note-pages") || !strings.Contains(recorded, "Note-isbn") {
			t.Errorf("the site branch's %s:\n%s\nwant isbn without pages", file, recorded)
		}
		sc.wantRecordMerge(head)
	})
	t.Run("flow agent tools row", func(t *testing.T) {
		sc := cloneSite(t, func(s *sitetest.Site) {
			seedTool(s, "grep")
			seedTool(s, "find")
			s.Seed("Flow Agent", "helper", map[string]any{
				"agent_name": "helper", "is_system_generated": 0,
				"tools": []any{map[string]any{"tool": "grep"}, map[string]any{"tool": "find"}},
			})
		})
		sc.editJSON(agentJSON, func(doc map[string]any) {
			tools, _ := rowMaps(doc["tools"])
			doc["tools"] = []any{tools[0]}
		})
		sc.commit("drop the find tool")
		head, before := sc.refs()

		sc.mustPush(Options{Confirm: func(string) (bool, error) { return false, nil }})
		sc.wantNoWrites()
		if gotHead, tip := sc.refs(); gotHead != head || tip != before {
			t.Errorf("a declined row deletion moved HEAD or the site branch")
		}

		sc.mustPush(Options{Confirm: func(string) (bool, error) { return true, nil }})
		if got := sc.sent(); !slices.Equal(got, []string{"PUT Flow Agent/helper"}) {
			t.Errorf("writes %q, want the update of helper", got)
		}
		tools, _ := rowMaps(sc.readJSON(sc.tip(), agentJSON)["tools"])
		if len(tools) != 1 || tools[0]["tool"] != "grep" {
			t.Errorf("the site branch's tools %v, want grep alone", tools)
		}
		sc.wantRecordMerge(head)
	})
}

// 3. When document k of n fails, the site branch records the documents
// already written and nothing else, the failed and unsent ones stay local
// edits, and a rerun sends only them.
func TestScenario3PartialFailure(t *testing.T) {
	sc := threeScripts(t)
	head, _ := sc.refs()
	sc.site.FailOn(http.MethodPut, "Server Script", "B", http.StatusExpectationFailed,
		"ValidationError", "B is not a valid script")

	res, err := sc.push(Options{})
	if errs.ExitCode(err) != errs.ExitFailure {
		t.Fatalf("exit %d (%v), want 1", errs.ExitCode(err), err)
	}
	var text bytes.Buffer
	if err := res.RenderText(&text, false); err != nil {
		t.Fatal(err)
	}
	want := "updated  Server Script A\nfailed   Server Script B: B is not a valid script\nnot sent Server Script C\n"
	if text.String() != want {
		t.Errorf("summary:\n%s\nwant:\n%s", text.String(), want)
	}
	tip := sc.tip()
	if got := sc.show(tip, "projects/server_script/a.py"); got != "A = 2" {
		t.Errorf("the site branch's a.py %q, want A's new state", got)
	}
	for _, p := range []string{"projects/server_script/b.py", "projects/server_script/c.py"} {
		if got := sc.show(tip, p); strings.Contains(got, "= 2") {
			t.Errorf("the site branch's %s holds the unpushed edit %q", p, got)
		}
	}
	if got := sc.diffNames(tip, "HEAD", false); !slices.Equal(got,
		[]string{"projects/server_script/b.py", "projects/server_script/c.py"}) {
		t.Errorf("site branch to HEAD changes %q, want b.py and c.py", got)
	}
	sc.wantRecordMerge(head)

	sc.site.ClearFailures()
	if _, err := sc.rerun(Options{}); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if got := sc.sent(); !slices.Equal(got, []string{"PUT Server Script/B", "PUT Server Script/C"}) {
		t.Errorf("rerun writes %q, want B and C only", got)
	}
	if got := sc.diffNames(sc.tip(), "HEAD", true); len(got) != 0 {
		t.Errorf("site branch and HEAD differ after the rerun: %q", got)
	}
}

// 4. When the first document fails, nothing is recorded: the site branch,
// HEAD and the files are as they were, and the edit is kept.
func TestScenario4FirstDocumentFails(t *testing.T) {
	sc := threeScripts(t)
	head, before := sc.refs()
	sc.site.FailOn(http.MethodPut, "Server Script", "A", http.StatusExpectationFailed,
		"ValidationError", "A is not a valid script")

	res, err := sc.push(Options{})
	if errs.ExitCode(err) != errs.ExitFailure || len(res.Written) != 0 {
		t.Fatalf("result %+v, err %v; want nothing written and exit 1", res, err)
	}
	if gotHead, tip := sc.refs(); gotHead != head || tip != before || res.SiteTip != before {
		t.Errorf("HEAD %s -> %s, site branch %s -> %s; want both unchanged", head, gotHead, before, tip)
	}
	if status := sc.git("status", "--porcelain"); status != "" {
		t.Errorf("status:\n%s", status)
	}
	if data, _ := os.ReadFile(filepath.Join(sc.dir, "projects/server_script/a.py")); string(data) != "A = 2\n" {
		t.Errorf("a.py holds %q, want the edit kept", data)
	}
}

// 5. From a subdirectory of an export that is itself a subdirectory of a
// larger repository, the push sends the export's change and its merge
// changes only the export's files.
func TestScenario5SubdirectoryExport(t *testing.T) {
	gitEnv(t)
	s := sitetest.New(t)
	s.Seed("Module Def", "Custom", map[string]any{"app_name": "frappe", "module_name": "Custom"})
	s.Seed("Server Script", "price", map[string]any{
		"module": "Custom", "script_type": "API", "api_method": "price", "script": "p = 1",
	})
	cloned := filepath.Join(t.TempDir(), "acme")
	err := pull.Clone(t.Context(), []string{s.URL(), cloned}, pull.CloneOptions{
		APIKey: "key", APISecret: "secret", NonInteractive: true, Runner: run.Exec{}, Exclude: pushExcludes,
	})
	if err != nil {
		t.Fatalf("clone: %v", err)
	}

	// The repository: other files, and the export at sites/catalog with
	// its site branch.
	root := t.TempDir()
	f := &fixture{t: t, root: root, dir: filepath.Join(root, "sites", "catalog")}
	f.git("init", "-q", "-b", "main")
	f.write(map[string]string{"../../README.md": "app\n", "../../other/notes.txt": "notes\n"})
	f.commit("app")
	f.git("fetch", "-q", cloned, "refs/heads/"+siteBranch)
	f.git("read-tree", "--prefix=sites/catalog/", "-u", "FETCH_HEAD")
	f.commit("add the catalog export")
	f.site()
	creds, err := os.ReadFile(filepath.Join(cloned, ".weg", "credentials.toml"))
	if err != nil {
		t.Fatal(err)
	}
	f.write(map[string]string{".weg/credentials.toml": string(creds)})
	sc := &scenario{fixture: f, site: s, events: &eventLog{}, baseWrites: len(s.Writes())}
	sc.write(map[string]string{"custom/server_script/price.py": "p = 2\n"})
	sc.commit("edit price")
	head, _ := sc.refs()

	_, err = Push(t.Context(), Options{Dir: filepath.Join(sc.dir, "custom"), Runner: run.Exec{}, Events: sc.events})
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if got := sc.sent(); !slices.Equal(got, []string{"PUT Server Script/price"}) {
		t.Errorf("writes %q, want the update of price", got)
	}
	if got := sc.show(sc.tip(), "custom/server_script/price.py"); got != "p = 2" {
		t.Errorf("the site branch's price.py %q", got)
	}
	sc.wantRecordMerge(head)
	changed := sc.diffNames("HEAD^1", "HEAD", false)
	if len(changed) == 0 {
		t.Errorf("the merge changed nothing; want price's JSON at the site's modified")
	}
	for _, p := range changed {
		if !strings.HasPrefix(p, "sites/catalog/") {
			t.Errorf("the merge changed %s, outside the export", p)
		}
	}
	for _, p := range sc.diffNames(head+"^", sc.tip(), false) {
		if !strings.HasPrefix(p, "sites/catalog/") {
			t.Errorf("the site branch changed %s, outside the export", p)
		}
	}
}

// 6. With [scope] narrowed after the clone, a local edit and a local
// delete in a module outside it are never sent or asked about, the result
// lists them as excluded and their files stay as they are.
func TestScenario6ScopeNeverPushedOutside(t *testing.T) {
	sc := cloneSite(t, func(s *sitetest.Site) {
		s.Seed("Module Def", "Custom", map[string]any{"app_name": "frappe", "module_name": "Custom"})
		s.Seed("Server Script", "price", map[string]any{
			"module": "Custom", "script_type": "API", "api_method": "price", "script": "p = 1",
		})
		seedScript(s, "old")
	})
	config, err := site.LoadSiteConfig(sc.dir)
	if err != nil {
		t.Fatal(err)
	}
	config.Scope.Modules = []string{"Custom"}
	if err = config.Save(sc.dir); err != nil {
		t.Fatal(err)
	}
	sc.commit("narrow the scope to Custom")
	oldJSON, oldCode := "projects/server_script/old.json", "projects/server_script/old.py"
	sc.remove(oldJSON, oldCode)
	sc.write(map[string]string{calcCode: "x = 4\n", "custom/server_script/price.py": "p = 2\n"})
	sc.commit("edit calc and price, delete old")
	head, before := sc.refs()
	requests := len(sc.site.Requests())

	res := sc.mustPush(Options{AllowDelete: true})
	if got := sc.sent(); !slices.Equal(got, []string{"PUT Server Script/price"}) {
		t.Errorf("writes %q, want price only", got)
	}
	for _, r := range sc.site.Requests()[requests:] {
		named := r.Path + "?" + r.Query
		if strings.Contains(named, "calc") || strings.Contains(named, "/old") || strings.Contains(named, `"old"`) {
			t.Errorf("the push asked the site about a document outside the scope: %s %s?%s", r.Method, r.Path, r.Query)
		}
	}
	if want := []string{calcJSON, oldJSON}; !slices.Equal(res.Excluded, want) {
		t.Errorf("excluded %q, want %q", res.Excluded, want)
	}
	if data, _ := os.ReadFile(filepath.Join(sc.dir, calcCode)); string(data) != "x = 4\n" {
		t.Errorf("calc.py holds %q, want the edit kept", data)
	}
	if _, err := os.Stat(filepath.Join(sc.dir, oldJSON)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("old.json is back in the work tree")
	}
	tip := sc.tip()
	if !sc.has(tip, oldJSON) || sc.show(tip, calcCode) != sc.show(before, calcCode) {
		t.Errorf("the site branch changed a document outside the scope")
	}
	sc.wantRecordMerge(head)
}

// cancelSink cancels the push after its first written document.
type cancelSink struct {
	cancel context.CancelFunc
	log    *eventLog
}

func (s cancelSink) Event(ev progress.Event) {
	s.log.Event(ev)
	if strings.HasPrefix(ev.Text, "updated ") {
		s.cancel()
	}
}

// 7. An interrupt after the first write stops the push with exit 130; the
// written document is still recorded and a rerun sends the rest.
func TestScenario7Interrupt(t *testing.T) {
	sc := threeScripts(t)
	head, _ := sc.refs()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	_, err := Push(ctx, Options{Dir: sc.dir, Runner: run.Exec{}, Events: cancelSink{cancel, sc.events}})
	if got := errs.ExitCode(err); got != errs.ExitInterrupted {
		t.Fatalf("exit %d (%v), want 130", got, err)
	}
	if got := sc.sent(); !slices.Equal(got, []string{"PUT Server Script/A"}) {
		t.Errorf("writes %q, want A only", got)
	}
	if got := sc.show(sc.tip(), "projects/server_script/a.py"); got != "A = 2" {
		t.Errorf("the site branch's a.py %q, want A recorded", got)
	}
	sc.wantRecordMerge(head)

	if _, err := sc.rerun(Options{}); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if got := sc.sent(); !slices.Equal(got, []string{"PUT Server Script/B", "PUT Server Script/C"}) {
		t.Errorf("rerun writes %q, want B and C only", got)
	}
}

// oldExport makes the export look like one made before the site branch:
// no branch, and .weg/last_push_commit naming commit.
func (sc *scenario) oldExport(commit string) {
	sc.t.Helper()
	sc.git("update-ref", "-d", "refs/heads/"+siteBranch)
	sc.write(map[string]string{export.PushBaselineFile: commit + "\n"})
}

// baselineFile returns .weg/last_push_commit, and whether it exists.
func (sc *scenario) baselineFile() (string, bool) {
	sc.t.Helper()
	b, err := os.ReadFile(filepath.Join(sc.dir, export.PushBaselineFile))
	if errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	if err != nil {
		sc.t.Fatal(err)
	}
	return string(b), true
}

// hasSiteBranch reports whether the site branch exists.
func (sc *scenario) hasSiteBranch() bool {
	sc.t.Helper()
	c := run.Cmd{Name: "git", Args: []string{"rev-parse", "--verify", "-q", "refs/heads/" + siteBranch}, Dir: sc.root}
	return run.Exec{}.Run(sc.t.Context(), c) == nil
}

// 8. An export from before the site branch, with only its push baseline
// file, migrates on its first push: the push creates the site branch at
// the file's commit, removes the file and sends only the two commits made
// after it. A dry run first migrates nothing.
func TestScenario8OldExportMigrates(t *testing.T) {
	sc := cloneSite(t, func(s *sitetest.Site) { seedScript(s, "A") })
	old := sc.tip()
	sc.oldExport(old)
	sc.editCalc()
	sc.write(map[string]string{"projects/server_script/a.py": "A = 2\n"})
	sc.commit("edit A")
	head := sc.git("rev-parse", "HEAD")

	if _, err := sc.push(Options{DryRun: true}); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if _, ok := sc.baselineFile(); !ok || sc.hasSiteBranch() {
		t.Errorf("after a dry run the file exists %v and the site branch exists %v; want the export untouched",
			ok, sc.hasSiteBranch())
	}

	res := sc.mustPush(Options{})
	got := sc.sent()
	slices.Sort(got)
	if want := []string{"PUT Server Script/A", "PUT Server Script/calc"}; !slices.Equal(got, want) {
		t.Errorf("writes %q, want %q: the two commits after the baseline", got, want)
	}
	tip := sc.tip()
	if parent := sc.git("rev-parse", tip+"^"); parent != old || res.SiteTip != tip {
		t.Errorf("site branch %s on %s, want one commit on the baseline %s", tip, parent, old)
	}
	if got := sc.show(tip, calcCode); got != "x = 4" {
		t.Errorf("the site branch's calc.py %q", got)
	}
	if content, ok := sc.baselineFile(); ok {
		t.Errorf("%s still holds %q after the migration", export.PushBaselineFile, content)
	}
	sc.wantRecordMerge(head)
}

// A push of an old export with nothing to send still migrates it: the
// site branch starts at the baseline and the file goes, with no write.
func TestPushWithNothingToSendMigratesOldExport(t *testing.T) {
	sc := cloneSite(t, nil)
	old := sc.tip()
	sc.oldExport(old)
	head := sc.git("rev-parse", "HEAD")

	sc.mustPush(Options{})
	sc.wantNoWrites()
	if gotHead, tip := sc.refs(); gotHead != head || tip != old {
		t.Errorf("HEAD %s, site branch %s; want HEAD %s and the branch created at the baseline %s", gotHead, tip, head, old)
	}
	if content, ok := sc.baselineFile(); ok {
		t.Errorf("%s still holds %q", export.PushBaselineFile, content)
	}
}

// A push baseline file that is not a commit, or not an ancestor of HEAD
// (after an amend), cannot start the site branch: starting at HEAD would
// mark the unpushed edit as pushed. The push refuses with exit 3 before it
// asks the site anything, keeps the file and creates no branch.
func TestPushRefusesUnknownPushBaseline(t *testing.T) {
	for _, tc := range []struct {
		name     string
		baseline func(sc *scenario) string
	}{
		{"not a commit", func(*scenario) string { return "1111111111111111111111111111111111111111" }},
		{"not an ancestor", func(sc *scenario) string {
			pushed := sc.git("rev-parse", "HEAD")
			sc.write(map[string]string{calcCode: "x = 5\n"})
			sc.git("commit", "-q", "--amend", "-a", "-m", "edit calc, amended")
			return pushed
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc := cloneSite(t, nil)
			sc.editCalc()
			sc.oldExport(tc.baseline(sc))
			want, _ := sc.baselineFile()
			head := sc.git("rev-parse", "HEAD")
			requests := len(sc.site.Requests())

			_, err := sc.push(Options{})
			if e := wantCode(t, err, errs.CodeUnknownPushBaseline); e.Hint == "" {
				t.Error("the refusal gives no hint")
			}
			if got := errs.ExitCode(err); got != errs.ExitRefused {
				t.Errorf("exit code %d, want 3", got)
			}
			if got := sc.site.Requests()[requests:]; len(got) != 0 {
				t.Errorf("the site received %d requests, want none: %+v", len(got), got)
			}
			if got, ok := sc.baselineFile(); !ok || got != want {
				t.Errorf("%s = %q (exists %v), want it kept as %q", export.PushBaselineFile, got, ok, want)
			}
			if sc.hasSiteBranch() || sc.git("rev-parse", "HEAD") != head {
				t.Error("the refused push created the site branch or moved HEAD")
			}
		})
	}
}

// A per-DocType file whose rows the push finished only in part records
// just the finished rows over the site branch's file: a site change to
// another row made during the push waits for the next pull instead of
// reaching the site branch unmerged, where the next push would undo it.
// HEAD keeps the failed row's edit, and the rerun, which finishes the
// file, records and takes the site's whole file.
func TestPushRecordsOnlyTheFinishedRowsOfAFile(t *testing.T) {
	sc := cloneSiteExcluding(t, pushExcludesWithout("custom_field"), func(s *sitetest.Site) {
		s.Seed("DocType", "Note", map[string]any{"module": "Projects"})
		for _, f := range []string{"isbn", "pages", "year"} {
			s.Seed("Custom Field", "Note-"+f, map[string]any{
				"dt": "Note", "fieldname": f, "label": f, "fieldtype": "Data", "is_system_generated": 0,
			})
		}
	})
	file := export.FilePath(site.EntityCustomField, "Note", "Projects")
	sc.editJSON(file, func(doc map[string]any) {
		rows, _ := rowMaps(doc["custom_fields"])
		for _, row := range rows {
			if row["fieldname"] != "year" {
				row["label"] = fmt.Sprint("local ", row["fieldname"])
			}
		}
	})
	sc.commit("relabel isbn and pages")
	sc.site.FailOn(http.MethodPut, "Custom Field", "Note-pages", http.StatusExpectationFailed,
		"ValidationError", "pages is not valid")
	once := false
	sc.site.BeforeWrite(func(sitetest.Request) {
		if !once {
			once = true
			sc.site.Set("Custom Field", "Note-year", "label", "site year")
		}
	})
	labels := func(rev string) map[string]any {
		rows, _ := rowMaps(sc.readJSON(rev, file)["custom_fields"])
		out := map[string]any{}
		for _, row := range rows {
			out[fmt.Sprint(row["fieldname"])] = row["label"]
		}
		return out
	}

	if _, err := sc.push(Options{}); errs.ExitCode(err) != errs.ExitFailure {
		t.Fatalf("push: %v, want exit 1", err)
	}
	want := map[string]any{"isbn": "local isbn", "pages": "pages", "year": "year"}
	if got := labels(sc.tip()); !maps.Equal(got, want) {
		t.Errorf("the site branch's labels %v, want %v", got, want)
	}
	want = map[string]any{"isbn": "local isbn", "pages": "local pages", "year": "year"}
	if got := labels("HEAD"); !maps.Equal(got, want) {
		t.Errorf("HEAD's labels %v, want %v", got, want)
	}

	sc.site.ClearFailures()
	if _, err := sc.rerun(Options{}); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if got := sc.sent(); !slices.Equal(got, []string{"PUT Custom Field/Note-pages"}) {
		t.Errorf("rerun writes %q, want pages only", got)
	}
	want = map[string]any{"isbn": "local isbn", "pages": "local pages", "year": "site year"}
	for _, rev := range []string{sc.tip(), "HEAD"} {
		if got := labels(rev); !maps.Equal(got, want) {
			t.Errorf("labels at %s %v, want %v", rev, got, want)
		}
	}
}

// A row created in a per-DocType file the push finished only in part, here
// because the deletion of another row was declined, reaches HEAD under
// the name the site gave it, while the declined deletion stays a local
// edit. The rerun therefore never creates the row a second time.
func TestPushRecordsACreatedRowBesideADeclinedDeletion(t *testing.T) {
	sc, file := notesWithTwoFields(t)
	sc.addYear(file, func(row map[string]any) bool { return row["fieldname"] != "pages" })
	sc.commit("add year, drop pages")
	decline := Options{Confirm: func(string) (bool, error) { return false, nil }}
	head := sc.git("rev-parse", "HEAD")

	sc.mustPush(decline)
	sc.wantRecordMerge(head)
	if got := sc.sent(); !slices.Equal(got, []string{"POST Custom Field/"}) {
		t.Fatalf("writes %q, want the create of year", got)
	}
	created := sc.rowNames(sc.tip(), file)["year"]
	if created == nil {
		t.Fatal("the site branch does not record year")
	}
	if got := sc.rowNames("HEAD", file); !maps.Equal(got, map[string]any{"isbn": "Note-isbn", "year": created}) {
		t.Errorf("HEAD's rows %v, want isbn and year as %v, and pages still dropped", got, created)
	}

	if _, err := sc.rerun(decline); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	sc.wantNoWrites()
	if _, ok := sc.site.Get("Custom Field", "Note-pages"); !ok {
		t.Error("the declined deletion of pages reached the site")
	}
}

// A row created in a per-DocType file where the update of another row
// failed reaches HEAD under the name the site gave it, while the failed
// row keeps its local edit, and the rerun sends only that row.
func TestPushRecordsACreatedRowBesideAFailedUpdate(t *testing.T) {
	sc, file := notesWithTwoFields(t)
	sc.addYear(file, func(row map[string]any) bool {
		if row["fieldname"] == "pages" {
			row["label"] = "local pages"
		}
		return true
	})
	sc.commit("add year, relabel pages")
	sc.site.FailOn(http.MethodPut, "Custom Field", "Note-pages", http.StatusExpectationFailed,
		"ValidationError", "pages is not valid")
	head := sc.git("rev-parse", "HEAD")

	if _, err := sc.push(Options{}); errs.ExitCode(err) != errs.ExitFailure {
		t.Fatalf("push: %v, want exit 1", err)
	}
	sc.wantRecordMerge(head)
	created := sc.rowNames(sc.tip(), file)["year"]
	if created == nil {
		t.Fatal("the site branch does not record year")
	}
	if got := sc.rowNames("HEAD", file)["year"]; got != created {
		t.Errorf("HEAD's year is named %v, want %v", got, created)
	}
	if rows, _ := rowMaps(sc.readJSON("HEAD", file)["custom_fields"]); !slices.ContainsFunc(rows,
		func(row map[string]any) bool { return row["fieldname"] == "pages" && row["label"] == "local pages" }) {
		t.Error("HEAD lost the failed edit of pages")
	}

	sc.site.ClearFailures()
	if _, err := sc.rerun(Options{}); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if got := sc.sent(); !slices.Equal(got, []string{"PUT Custom Field/Note-pages"}) {
		t.Errorf("rerun writes %q, want pages only", got)
	}
}

// notesWithTwoFields clones a site whose DocType Note has the Custom
// Fields isbn and pages, and returns the scenario and their file.
func notesWithTwoFields(t *testing.T) (*scenario, string) {
	t.Helper()
	sc := cloneSiteExcluding(t, pushExcludesWithout("custom_field"), func(s *sitetest.Site) {
		s.Seed("DocType", "Note", map[string]any{"module": "Projects"})
		for _, f := range []string{"isbn", "pages"} {
			s.Seed("Custom Field", "Note-"+f, map[string]any{
				"dt": "Note", "fieldname": f, "label": f, "fieldtype": "Data", "is_system_generated": 0,
			})
		}
	})
	return sc, export.FilePath(site.EntityCustomField, "Note", "Projects")
}

// addYear keeps the rows of the Custom Field file that keep, after it
// has edited them, and adds a year field without a name.
func (sc *scenario) addYear(file string, keep func(row map[string]any) bool) {
	sc.t.Helper()
	sc.editJSON(file, func(doc map[string]any) {
		rows, _ := rowMaps(doc["custom_fields"])
		var kept []any
		for _, row := range rows {
			if keep(row) {
				kept = append(kept, row)
			}
		}
		doc["custom_fields"] = append(kept, map[string]any{
			"doctype": "Custom Field", "dt": "Note", "fieldname": "year", "label": "year",
			"fieldtype": "Data", "is_system_generated": 0,
		})
	})
}

// rowNames maps each row of the Custom Field file at rev to its name.
func (sc *scenario) rowNames(rev, file string) map[string]any {
	sc.t.Helper()
	rows, _ := rowMaps(sc.readJSON(rev, file)["custom_fields"])
	out := map[string]any{}
	for _, row := range rows {
		out[fmt.Sprint(row["fieldname"])] = row["name"]
	}
	return out
}

// A push run while the site branch itself is checked out refuses, with
// exit 3 and site_branch_checked_out, before it asks the site anything:
// recording the push moves the site branch with update-ref, which would
// leave the index and work tree of the checked-out branch behind it. The
// branch tip, HEAD, the index and the work tree stay as they were.
func TestPushRefusesWhileSiteBranchIsCheckedOut(t *testing.T) {
	sc := cloneSite(t, nil)
	sc.editCalc()
	sc.git("switch", "-q", siteBranch)
	state := func() []string {
		return []string{
			sc.git("symbolic-ref", "HEAD"), sc.tip(), sc.git("ls-files", "-s"),
			sc.git("status", "--porcelain", "--untracked-files=all"), sc.show("HEAD", calcCode),
		}
	}
	before := state()
	calc, err := os.ReadFile(filepath.Join(sc.dir, calcCode))
	if err != nil {
		t.Fatal(err)
	}
	requests := len(sc.site.Requests())

	_, err = sc.push(Options{})
	e := wantCode(t, err, "site_branch_checked_out")
	if !strings.Contains(e.Message, siteBranch) || !strings.Contains(e.Hint, "git switch") {
		t.Errorf("refusal = %q (hint %q), want it to name %s and say to switch away", e.Message, e.Hint, siteBranch)
	}
	if got := sc.site.Requests()[requests:]; len(got) != 0 {
		t.Errorf("the site received %d requests, want none: %+v", len(got), got)
	}
	if after := state(); !slices.Equal(after, before) {
		t.Errorf("the refused push changed the repository:\n got %q\nwant %q", after, before)
	}
	if got, err := os.ReadFile(filepath.Join(sc.dir, calcCode)); err != nil || !bytes.Equal(got, calc) {
		t.Errorf("%s = %q (%v), want the work tree unchanged: %q", calcCode, got, err, calc)
	}
}
