/*
Copyright © 2025 Gavin <me@gavv.in>

Scenarios for the kinds of Version a pull replays: updates, inserts with and
without an insert Version, child table row changes, renames, identical
Versions and the context keys a Version carries besides its diff.
*/
package pull

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/history"
	remote "github.com/gavindsouza/weg/internal/remote/site"
)

var (
	kindsLastSync = time.Date(2026, 10, 20, 5, 0, 0, 0, time.UTC) // 07:00 Berlin
	kindsUntil    = time.Date(2026, 10, 21, 5, 0, 0, 0, time.UTC)
)

// siteTime is a time of the scenario day as the site (Europe/Berlin)
// records it.
func siteTime(clock string) string { return "2026-10-20 " + clock + ".000000" }

// gitTime is that time as a replayed commit carries it.
func gitTime(clock string) string { return "2026-10-20T" + clock + "+02:00" }

// newKindsSite is a fake site with four users.
func newKindsSite(t *testing.T) *fakeHistorySite {
	t.Helper()
	site := newFakeHistorySite(t)
	site.users = map[string]string{
		"alice@example.com": "Alice", "bob@example.com": "Bob",
		"carol@example.com": "Carol", "dave@example.com": "Dave",
	}
	return site
}

// kindsVersion is a Version row of docname at clock by owner, its data
// being diff as JSON.
func kindsVersion(t *testing.T, name, doctype, docname, owner, clock string, diff map[string]any) remote.VersionRecord {
	t.Helper()
	data, err := json.Marshal(diff)
	if err != nil {
		t.Fatal(err)
	}
	return remote.VersionRecord{
		Name: name, RefDoctype: doctype, Docname: docname, Owner: owner,
		Creation: siteTime(clock), Data: string(data),
	}
}

// saved is the data of the Version an edit writes on v15 and v16: the four
// diff lists, of which only changed is given here, and two context keys.
func saved(changed ...[]any) map[string]any {
	return map[string]any{
		"added": []any{}, "changed": changed, "removed": []any{}, "row_changed": []any{},
		"data_import": nil, "updater_reference": nil,
	}
}

// rows is the data of a Version that changes child table rows only.
func rows(key string, entries ...[]any) map[string]any {
	diff := map[string]any{"added": []any{}, "changed": []any{}, "removed": []any{}, "row_changed": []any{}}
	diff[key] = entries
	return diff
}

// committedCalc is the Server Script Calc as committed before the window.
func committedCalc() map[string]any {
	return map[string]any{
		"doctype": "Server Script", "name": "Calc", "module": "Projects", "script_type": "API",
		"api_method": "calc", "script": "x = 1", "disabled": 0,
		"owner": "admin@example.com", "creation": "2026-01-01 09:00:00.000000",
		"modified": "2026-10-01 10:00:00.000000", "modified_by": "admin@example.com",
	}
}

// calcEntity is the committed Server Script Calc, which the site still has
// unchanged where a scenario is about other documents.
func calcEntity() remote.Entity {
	return entityAt(remote.EntityServerScript, "Calc", "Projects", calcPath, committedCalc())
}

// clientScript is a Client Script created at clock by owner.
func clientScript(name, script, owner, clock string) map[string]any {
	return map[string]any{
		"doctype": "Client Script", "name": name, "dt": "Project", "enabled": 1, "script": script,
		"owner": owner, "creation": siteTime(clock), "modified": siteTime(clock), "modified_by": owner,
	}
}

// edited is doc as a save by by at clock leaves it, with kv set.
func edited(doc map[string]any, by, clock string, kv ...any) map[string]any {
	return copyDoc(doc, append(kv, "modified", siteTime(clock), "modified_by", by)...)
}

func clientScriptPath(name string) string {
	return export.FilePath(remote.EntityClientScript, name, "Projects")
}

// timeline renders commits as "<author> <author date> <files>".
func timeline(commits []loggedCommit) []string {
	out := make([]string, 0, len(commits))
	for _, c := range commits {
		out = append(out, fmt.Sprintf("%s %s %s", c.author, c.authorDate, strings.Join(c.files, ",")))
	}
	return out
}

// reconcile is the line timeline gives the reconcile commit that closes a
// pull and changes the files given besides last_sync.
func reconcile(files ...string) string {
	return "Weg " + strings.Replace(fixedGitDate, "+00:00", "Z", 1) + " " +
		strings.Join(append([]string{".weg/site.toml"}, files...), ",")
}

// logReplay logs the commits after base, oldest first, with the files each
// one changes.
func logReplay(t *testing.T, dir, base string) {
	t.Helper()
	rng := "HEAD"
	if base != "" {
		rng = base + "..HEAD"
	}
	t.Logf("git log:\n%s", gitRun(t, dir, "log", "--reverse", "--format=%an %ad %s", "--name-status", rng))
}

// pullKinds commits base, as last pushed, pulls current at kindsUntil and
// returns the commits the pull made after the base commit, logging them.
func pullKinds(t *testing.T, site *fakeHistorySite, base, current []remote.Entity) (*historyRepo, []loggedCommit) {
	t.Helper()
	repo := newHistoryRepo(t, site, kindsLastSync, base)
	baseSHA := gitRun(t, repo.dir, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(repo.dir, ".weg", "last_push_commit"), []byte(baseSHA))
	if err := repo.pull(kindsUntil, current); err != nil {
		t.Fatalf("pull: %v", err)
	}
	logReplay(t, repo.dir, baseSHA)
	return repo, repo.log(baseSHA)
}

func checkTimeline(t *testing.T, got []loggedCommit, want ...string) {
	t.Helper()
	have := timeline(got)
	if strings.Join(have, "\n") != strings.Join(want, "\n") {
		t.Fatalf("commits:\n%s\nwant:\n%s", strings.Join(have, "\n"), strings.Join(want, "\n"))
	}
}

// checkHolds fails the test unless the commit holds doc, whole, at path.
func checkHolds(t *testing.T, repo *historyRepo, c loggedCommit, path string, doc map[string]any) {
	t.Helper()
	if got, want := repo.showDoc(c.sha, path), exportedJSON(t, path, doc); got != want {
		t.Errorf("%s by %s holds:\n%s\nwant:\n%s", path, c.author, got, want)
	}
}

// body is a commit's message after its subject.
func body(t *testing.T, dir, sha string) string {
	t.Helper()
	msg := gitRun(t, dir, "log", "-1", "--format=%B", sha)
	_, rest, _ := strings.Cut(msg, "\n")
	return strings.TrimSpace(rest)
}

// Each kind of Version a pull meets replays as the commits ADR 0012
// decisions 3 to 5 give it, and every commit holds the whole document.
func TestPullVersionKinds(t *testing.T) {
	t.Run("update", testKindsUpdate)
	t.Run("created_in_window", testKindsCreated)
	t.Run("created_and_edited", testKindsCreatedAndEdited)
	t.Run("insert_version", testKindsInsertVersion)
	t.Run("insert_version_clone", testKindsInsertVersionClone)
	t.Run("child_rows", testKindsChildRows)
	t.Run("rename", testKindsRename)
	t.Run("identical_versions", testKindsIdenticalVersions)
	t.Run("context_keys", testKindsContextKeys)
}

// Two updates give a commit each by their editors at their times; the
// first holds the whole committed document with its change applied.
func testKindsUpdate(t *testing.T) {
	site := newKindsSite(t)
	calc := committedCalc()
	now := edited(calc, "bob@example.com", "10:00:00", "script", "x = 2", "disabled", 1)
	site.versions = []remote.VersionRecord{
		kindsVersion(t, "v1", "Server Script", "Calc", "alice@example.com", "09:00:00",
			saved([]any{"script", "x = 1", "x = 2"})),
		kindsVersion(t, "v2", "Server Script", "Calc", "bob@example.com", "10:00:00",
			saved([]any{"disabled", 0, 1})),
	}
	repo, got := pullKinds(t, site,
		[]remote.Entity{entityAt(remote.EntityServerScript, "Calc", "Projects", calcPath, calc)},
		[]remote.Entity{entityAt(remote.EntityServerScript, "Calc", "Projects", calcPath, now)})

	checkTimeline(t, got,
		"Alice "+gitTime("09:00:00")+" "+calcPath,
		"Bob "+gitTime("10:00:00")+" "+calcPath,
		reconcile())
	checkHolds(t, repo, got[0], calcPath, copyDoc(calc, "script", "x = 2"))
	checkHolds(t, repo, got[1], calcPath, now)
}

// A document created inside the window and never edited has no Version on
// v15 and v16: one create commit by its owner at its creation holds it.
func testKindsCreated(t *testing.T) {
	site := newKindsSite(t)
	greeter := clientScript("Greeter", "hello()", "carol@example.com", "10:00:00")
	path := clientScriptPath("Greeter")
	repo, got := pullKinds(t, site, []remote.Entity{calcEntity()},
		[]remote.Entity{calcEntity(), entityAt(remote.EntityClientScript, "Greeter", "Projects", path, greeter)})

	checkTimeline(t, got, "Carol "+gitTime("10:00:00")+" "+path, reconcile())
	if !strings.HasPrefix(got[0].subject, "feat(") {
		t.Errorf("create commit subject %q", got[0].subject)
	}
	checkHolds(t, repo, got[0], path, greeter)
}

// A document created and edited inside the window: the create commit holds
// the document as it is now with the edit undone, then the edit commit by
// its editor holds it as it is now.
func testKindsCreatedAndEdited(t *testing.T) {
	site := newKindsSite(t)
	created := clientScript("Banner", "a()", "carol@example.com", "11:00:00")
	now := edited(created, "dave@example.com", "12:00:00", "script", "b()")
	path := clientScriptPath("Banner")
	site.versions = []remote.VersionRecord{
		kindsVersion(t, "v1", "Client Script", "Banner", "dave@example.com", "12:00:00",
			saved([]any{"script", "a()", "b()"})),
	}
	repo, got := pullKinds(t, site, []remote.Entity{calcEntity()},
		[]remote.Entity{calcEntity(), entityAt(remote.EntityClientScript, "Banner", "Projects", path, now)})

	checkTimeline(t, got,
		"Carol "+gitTime("11:00:00")+" "+path,
		"Dave "+gitTime("12:00:00")+" "+path,
		reconcile())
	checkHolds(t, repo, got[0], path, created)
	checkHolds(t, repo, got[1], path, now)
}

// agentInsertSite is a site where Dave created the Client Script Agentic
// through weg on Frappe develop, which wrote an insert Version two seconds
// after the document's creation, and Alice then edited it through weg. It
// returns the document as created (stamped as the insert Version) and now.
func agentInsertSite(t *testing.T) (site *fakeHistorySite, created, now map[string]any) {
	t.Helper()
	site = newKindsSite(t)
	agent := map[string]any{"name": "weg", "via": "API"}
	now = edited(clientScript("Agentic", "q()", "dave@example.com", "13:00:00"), "alice@example.com", "14:00:00")
	created = edited(now, "dave@example.com", "13:00:02", "script", "p()")
	edit := rows("changed", []any{"script", "p()", "q()"})
	edit["agent"] = agent
	site.versions = []remote.VersionRecord{
		kindsVersion(t, "v-ins", "Client Script", "Agentic", "dave@example.com", "13:00:02",
			map[string]any{"agent": agent}),
		kindsVersion(t, "v-edit", "Client Script", "Agentic", "alice@example.com", "14:00:00", edit),
	}
	return site, created, now
}

// An insert Version (develop's agent shape) replaces the create commit a
// pull synthesizes from the document's creation: exactly one create, at the
// Version's creation by its owner, with the Agent trailer, then the edit.
func testKindsInsertVersion(t *testing.T) {
	site, created, now := agentInsertSite(t)
	path := clientScriptPath("Agentic")
	repo, got := pullKinds(t, site, []remote.Entity{calcEntity()},
		[]remote.Entity{calcEntity(), entityAt(remote.EntityClientScript, "Agentic", "Projects", path, now)})

	checkTimeline(t, got,
		"Dave "+gitTime("13:00:02")+" "+path,
		"Alice "+gitTime("14:00:00")+" "+path,
		reconcile())
	if !strings.HasPrefix(got[0].subject, "feat(") || strings.HasPrefix(got[1].subject, "feat(") {
		t.Errorf("subjects %q, %q: want one create, then an edit", got[0].subject, got[1].subject)
	}
	checkHolds(t, repo, got[0], path, created)
	checkHolds(t, repo, got[1], path, now)
	for _, c := range got[:2] {
		if b := body(t, repo.dir, c.sha); b != "Agent: weg via API" {
			t.Errorf("%s's commit body %q, want the Agent trailer", c.author, b)
		}
	}
}

// A clone replays the same insert Version as a create holding the whole
// document, where it used to commit nothing for it.
func testKindsInsertVersionClone(t *testing.T) {
	site, created, now := agentInsertSite(t)
	path := clientScriptPath("Agentic")
	dir := cloneHistory(t, site, []remote.Entity{
		entityAt(remote.EntityClientScript, "Agentic", "Projects", path, now),
	})
	logReplay(t, dir, "")

	shas := strings.Fields(gitRun(t, dir, "rev-list", "--reverse", "HEAD", "--", path))
	var got []string
	for _, sha := range shas {
		got = append(got, gitRun(t, dir, "log", "-1", "--format=%an %aI %s", sha))
	}
	if len(shas) < 2 || !strings.HasPrefix(got[0], "Dave "+gitTime("13:00:02")+" feat(") ||
		!strings.HasPrefix(got[1], "Alice "+gitTime("14:00:00")+" ") {
		t.Fatalf("commits of %s:\n%s\nwant Dave's create at 13:00:02, then Alice's edit", path, strings.Join(got, "\n"))
	}
	repo := &historyRepo{t: t, root: dir, dir: dir}
	checkHolds(t, repo, loggedCommit{sha: shas[0], author: "Dave"}, path, created)
	checkHolds(t, repo, loggedCommit{sha: shas[1], author: "Alice"}, path, now)
}

// cloneHistory replays the site's whole history, as a clone does, into a
// new repository holding the documents current, and returns it.
func cloneHistory(t *testing.T, fake *fakeHistorySite, current []remote.Entity) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_DATE", fixedGitDate)
	t.Setenv("GIT_COMMITTER_DATE", fixedGitDate)
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "config", "user.name", "weg-sync[bot]")
	gitRun(t, dir, "config", "user.email", "bot@example.com")
	gitRun(t, dir, "config", "commit.gpgsign", "false")
	cfg := remote.NewSiteConfig(fixedSiteURL, "test")
	cfg.Site.ClonedAt = fixedClonedAt
	eng := newTestEngine(t)
	ref, err := eng.newSiteRef(t.Context(), dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	fetcher := history.NewFetcher(remote.NewClient(fake.server.URL, "key", "secret"), cfg)
	loc, _, err := eng.siteLocation(t.Context(), fetcher, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	err = eng.reconstructHistory(t.Context(), historyRun{
		dir: dir, siteURL: fixedSiteURL, config: cfg, site: ref, fetcher: fetcher,
		result: &remote.FetchResult{Entities: current}, location: loc, until: kindsUntil,
	})
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	checkPinnedTip(t, gitRun(t, dir, "rev-parse", "HEAD"))
	return dir
}

// workflowState is a row of a Workflow's states table.
func workflowState(name, state string, idx int, allowEdit string) map[string]any {
	return map[string]any{
		"name": name, "doctype": "Workflow Document State", "parent": "Order Approval",
		"parentfield": "states", "parenttype": "Workflow", "idx": idx,
		"state": state, "doc_status": "0", "allow_edit": allowEdit,
	}
}

// reportColumn is a row of a Report's columns table.
func reportColumn(name, fieldname string, idx, width int) map[string]any {
	return map[string]any{
		"name": name, "doctype": "Report Column", "parent": "Sales Summary",
		"parentfield": "columns", "parenttype": "Report", "idx": idx,
		"fieldname": fieldname, "fieldtype": "Data", "width": width,
	}
}

// salesDoc is a document of doctype named name, filed under Selling, with
// the child table key holding table.
func salesDoc(doctype, name, key string, table ...map[string]any) map[string]any {
	list := make([]any, len(table))
	for i, r := range table {
		list[i] = r
	}
	return map[string]any{
		"doctype": doctype, "name": name, "module": "Selling",
		"owner": "admin@example.com", "creation": "2026-01-01 09:00:00.000000",
		"modified": "2026-10-01 10:00:00.000000", "modified_by": "admin@example.com",
		key: list,
	}
}

// Rows added, removed and changed in a Workflow's states and a Report's
// columns: every commit holds the whole document with its rows in idx
// order, numbered from 1 as Frappe numbers them on save.
func testKindsChildRows(t *testing.T) {
	site := newKindsSite(t)
	wfPath := export.FilePath(remote.EntityWorkflow, "Order Approval", "Selling")
	repPath := export.FilePath(remote.EntityReport, "Sales Summary", "Selling")

	draft, pending := workflowState("s1", "Draft", 1, "Sales User"), workflowState("s2", "Pending", 2, "Sales User")
	approved := workflowState("s3", "Approved", 3, "Sales Manager")
	wf := salesDoc("Workflow", "Order Approval", "states", draft, pending, approved)
	wf["document_type"] = "Sales Order"
	review := workflowState("s4", "Review", 3, "Sales Manager")

	customer, total := reportColumn("c1", "customer", 1, 100), reportColumn("c2", "total", 2, 100)
	rep := salesDoc("Report", "Sales Summary", "columns", customer, total)
	rep["ref_doctype"], rep["is_standard"] = "Sales Order", "No"
	status := reportColumn("c3", "status", 1, 80)

	site.versions = []remote.VersionRecord{
		kindsVersion(t, "w1", "Workflow", "Order Approval", "alice@example.com", "09:00:00",
			rows("added", []any{"states", review})),
		kindsVersion(t, "w2", "Workflow", "Order Approval", "bob@example.com", "10:00:00",
			rows("removed", []any{"states", pending})),
		kindsVersion(t, "w3", "Workflow", "Order Approval", "carol@example.com", "11:00:00",
			rows("row_changed", []any{"states", 3, "s3", []any{[]any{"allow_edit", "Sales Manager", "Accounts Manager"}}})),
		kindsVersion(t, "r1", "Report", "Sales Summary", "dave@example.com", "12:00:00",
			rows("added", []any{"columns", status})),
		kindsVersion(t, "r2", "Report", "Sales Summary", "dave@example.com", "12:30:00",
			rows("removed", []any{"columns", copyDoc(customer, "idx", 2)})),
		kindsVersion(t, "r3", "Report", "Sales Summary", "alice@example.com", "13:00:00",
			rows("row_changed", []any{"columns", 2, "c2", []any{[]any{"width", 100, 120}}})),
	}
	at := func(row map[string]any, idx int, kv ...any) map[string]any {
		return copyDoc(row, append([]any{"idx", idx}, kv...)...)
	}
	wfNow := edited(salesDoc("Workflow", "Order Approval", "states",
		draft, at(review, 2), at(approved, 3, "allow_edit", "Accounts Manager")),
		"carol@example.com", "11:00:00", "document_type", "Sales Order")
	repNow := edited(salesDoc("Report", "Sales Summary", "columns", status, at(total, 2, "width", 120)),
		"alice@example.com", "13:00:00", "ref_doctype", "Sales Order", "is_standard", "No")

	repo, got := pullKinds(t, site,
		[]remote.Entity{
			entityAt(remote.EntityWorkflow, "Order Approval", "Selling", wfPath, wf),
			entityAt(remote.EntityReport, "Sales Summary", "Selling", repPath, rep),
		},
		[]remote.Entity{
			entityAt(remote.EntityWorkflow, "Order Approval", "Selling", wfPath, wfNow),
			entityAt(remote.EntityReport, "Sales Summary", "Selling", repPath, repNow),
		})

	checkTimeline(t, got,
		"Alice "+gitTime("09:00:00")+" "+wfPath,
		"Bob "+gitTime("10:00:00")+" "+wfPath,
		"Carol "+gitTime("11:00:00")+" "+wfPath,
		"Dave "+gitTime("12:00:00")+" "+repPath,
		"Dave "+gitTime("12:30:00")+" "+repPath,
		"Alice "+gitTime("13:00:00")+" "+repPath,
		reconcile())
	for _, c := range got {
		if strings.HasPrefix(c.subject, "feat(") {
			t.Errorf("%s's row change is committed as a create: %q", c.author, c.subject)
		}
	}
	withStates := func(states ...map[string]any) map[string]any {
		doc := salesDoc("Workflow", "Order Approval", "states", states...)
		doc["document_type"] = "Sales Order"
		return doc
	}
	withColumns := func(columns ...map[string]any) map[string]any {
		doc := salesDoc("Report", "Sales Summary", "columns", columns...)
		doc["ref_doctype"], doc["is_standard"] = "Sales Order", "No"
		return doc
	}
	checkHolds(t, repo, got[0], wfPath, withStates(draft, pending, review, at(approved, 4)))
	checkHolds(t, repo, got[1], wfPath, withStates(draft, at(review, 2), approved))
	checkHolds(t, repo, got[2], wfPath, wfNow)
	checkHolds(t, repo, got[3], repPath, withColumns(status, at(customer, 2), at(total, 3)))
	checkHolds(t, repo, got[4], repPath, withColumns(status, at(total, 2)))
	checkHolds(t, repo, got[5], repPath, repNow)
}

// A Report renamed inside the window: Frappe points its Versions at the
// new name, the old name answers 404 while Reports can be listed. The new
// file appears whole in the first replayed commit; the old one goes in the
// reconcile commit and keeps its history.
func testKindsRename(t *testing.T) {
	site := newKindsSite(t)
	site.listed = map[string]bool{"Report": true}
	oldPath := export.FilePath(remote.EntityReport, "Old Sales", "Selling")
	newPath := export.FilePath(remote.EntityReport, "New Sales", "Selling")
	report := func(name string) map[string]any {
		doc := salesDoc("Report", name, "columns", copyDoc(reportColumn("c1", "customer", 1, 100), "parent", name))
		doc["ref_doctype"], doc["is_standard"], doc["disabled"], doc["prepared_report"] = "Sales Order", "No", 0, 0
		return doc
	}
	old, renamed := report("Old Sales"), report("New Sales")
	now := edited(renamed, "bob@example.com", "10:00:00", "disabled", 1, "prepared_report", 1)
	site.docs = map[string]map[string]any{"Report/New Sales": now}
	site.versions = []remote.VersionRecord{
		kindsVersion(t, "v0", "Report", "New Sales", "admin@example.com", "06:00:00",
			saved([]any{"prepared_report", 1, 0})), // before the window: the last pull's
		kindsVersion(t, "v1", "Report", "New Sales", "alice@example.com", "09:00:00",
			saved([]any{"disabled", 0, 1})),
		kindsVersion(t, "v2", "Report", "New Sales", "bob@example.com", "10:00:00",
			saved([]any{"prepared_report", 0, 1})),
	}
	repo, got := pullKinds(t, site,
		[]remote.Entity{entityAt(remote.EntityReport, "Old Sales", "Selling", oldPath, old)},
		[]remote.Entity{entityAt(remote.EntityReport, "New Sales", "Selling", newPath, now)})

	checkTimeline(t, got,
		"Alice "+gitTime("09:00:00")+" "+newPath,
		"Bob "+gitTime("10:00:00")+" "+newPath,
		reconcile(oldPath))
	checkHolds(t, repo, got[0], newPath, copyDoc(now, "prepared_report", 0))
	checkHolds(t, repo, got[1], newPath, now)
	if repo.inHead("HEAD", oldPath) {
		t.Errorf("%s is still committed after the rename", oldPath)
	}
	if hist := gitRun(t, repo.dir, "log", "--format=%s", "--", oldPath); !strings.Contains(hist, "scheduled export") {
		t.Errorf("%s lost its history:\n%s", oldPath, hist)
	}
}

// Two consecutive Versions with identical diffs: the second changes nothing
// and makes no commit. A Version row the site lists twice is replayed once.
// Neither is warned about.
func testKindsIdenticalVersions(t *testing.T) {
	site := newKindsSite(t)
	calc := committedCalc()
	now := edited(calc, "carol@example.com", "10:00:00", "script", "x = 2", "disabled", 1)
	first := kindsVersion(t, "v1", "Server Script", "Calc", "alice@example.com", "09:00:00",
		saved([]any{"script", "x = 1", "x = 2"}))
	site.versions = []remote.VersionRecord{
		first,
		first,
		kindsVersion(t, "v2", "Server Script", "Calc", "bob@example.com", "09:30:00",
			saved([]any{"script", "x = 1", "x = 2"})),
		kindsVersion(t, "v3", "Server Script", "Calc", "carol@example.com", "10:00:00",
			saved([]any{"disabled", 0, 1})),
	}
	repo, got := pullKinds(t, site,
		[]remote.Entity{entityAt(remote.EntityServerScript, "Calc", "Projects", calcPath, calc)},
		[]remote.Entity{entityAt(remote.EntityServerScript, "Calc", "Projects", calcPath, now)})

	checkTimeline(t, got,
		"Alice "+gitTime("09:00:00")+" "+calcPath,
		"Carol "+gitTime("10:00:00")+" "+calcPath,
		reconcile())
	checkHolds(t, repo, got[0], calcPath, copyDoc(calc, "script", "x = 2"))
	if warns := recorded(t, repo.eng).texts(EventWarn); len(warns) > 0 {
		t.Errorf("warnings: %q", warns)
	}
}

// The context keys a Version carries besides its diff (data_import,
// updater_reference, impersonated_by, audit_user, agent) never reach a
// committed document; impersonated_by gives an Impersonated-By trailer.
func testKindsContextKeys(t *testing.T) {
	site := newKindsSite(t)
	calc := committedCalc()
	now := edited(calc, "bob@example.com", "10:00:00", "script", "x = 2", "disabled", 1)
	impersonated := saved([]any{"script", "x = 1", "x = 2"})
	impersonated["impersonated_by"] = "admin@example.com"
	impersonated["audit_user"] = "auditor@example.com"
	imported := clientScript("Imported", "i()", "carol@example.com", "11:00:00")
	importPath := clientScriptPath("Imported")
	site.versions = []remote.VersionRecord{
		kindsVersion(t, "v1", "Server Script", "Calc", "alice@example.com", "09:00:00", impersonated),
		kindsVersion(t, "v2", "Server Script", "Calc", "bob@example.com", "10:00:00",
			saved([]any{"disabled", 0, 1})),
		// The data-import insert shape.
		kindsVersion(t, "v3", "Client Script", "Imported", "carol@example.com", "11:00:01", map[string]any{
			"creation": siteTime("11:00:01"), "created_by": "carol@example.com", "data_import": "DI-0001",
			"updater_reference": map[string]any{"doctype": "Data Import", "docname": "DI-0001", "label": "Import"},
		}),
	}
	repo, got := pullKinds(t, site,
		[]remote.Entity{entityAt(remote.EntityServerScript, "Calc", "Projects", calcPath, calc)},
		[]remote.Entity{
			entityAt(remote.EntityServerScript, "Calc", "Projects", calcPath, now),
			entityAt(remote.EntityClientScript, "Imported", "Projects", importPath, imported),
		})

	checkTimeline(t, got,
		"Alice "+gitTime("09:00:00")+" "+calcPath,
		"Bob "+gitTime("10:00:00")+" "+calcPath,
		"Carol "+gitTime("11:00:01")+" "+importPath,
		reconcile())
	for _, c := range got {
		for _, f := range c.files {
			content := repo.show(c.sha, f)
			for _, key := range []string{
				"agent", "impersonated_by", "audit_user", "data_import", "updater_reference", "created_by",
			} {
				if strings.Contains(content, `"`+key+`"`) {
					t.Errorf("%s by %s carries %q:\n%s", f, c.author, key, content)
				}
			}
		}
	}
	checkHolds(t, repo, got[0], calcPath, copyDoc(calc, "script", "x = 2"))
	checkHolds(t, repo, got[2], importPath, imported)
	if b := body(t, repo.dir, got[0].sha); b != "Impersonated-By: admin@example.com" {
		t.Errorf("impersonated commit body %q", b)
	}
}
