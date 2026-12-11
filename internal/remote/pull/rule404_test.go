package pull

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	remote "github.com/gavindsouza/weg/internal/remote/site"
)

// The 404 rule: Frappe answers 404 both for a document it does not have
// and for a DocType it does not have, and a document the API user may not
// see can look missing too. A 404 deletes a file only when the same user
// can list that DocType; otherwise the file stays, with a warning that
// says why. Nothing that answers 404 is skipped without a word.

// rule404Gone is the pushed Server Script the site answers 404 for.
var rule404Gone = map[string]any{"doctype": "Server Script", "name": "Gone", "script": "g = 1"}

const rule404GonePath = "custom/server_script/gone.json"

// newRule404Repo is an export holding Gone and Keep, pushed as they are,
// whose site still has Keep.
func newRule404Repo(t *testing.T, site *fakeHistorySite, extra ...remote.Entity) (*historyRepo, string) {
	t.Helper()
	keep := map[string]any{"doctype": "Server Script", "name": "Keep", "script": "k = 1"}
	base := append([]remote.Entity{
		entityAt(remote.EntityServerScript, "Gone", "Custom", rule404GonePath, rule404Gone),
		entityAt(remote.EntityServerScript, "Keep", "Custom", "custom/server_script/keep.json", keep),
	}, extra...)
	repo := newHistoryRepo(t, site, deletionsLastSync, base)
	baseSHA := gitRun(t, repo.dir, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(repo.dir, ".weg", "last_push_commit"), []byte(baseSHA))
	site.docs = map[string]map[string]any{"Server Script/Keep": keep}
	return repo, baseSHA
}

// rule404Current is what the fetch lists: Keep.
func rule404Current() []remote.Entity {
	keep := map[string]any{"doctype": "Server Script", "name": "Keep", "script": "k = 1"}
	return []remote.Entity{entityAt(remote.EntityServerScript, "Keep", "Custom", "custom/server_script/keep.json", keep)}
}

// (a) GetDoc answers 404 and the same API user can list Server Script: the
// document was deleted, so the pushed file goes in the reconcile commit,
// and the removal line names it.
func TestRule404RemovesWhenTheDocTypeLists(t *testing.T) {
	site := newFakeHistorySite(t)
	repo, baseSHA := newRule404Repo(t, site)
	if err := repo.pull(deletionsUntil, rule404Current()); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if s := strings.Join(summarize(repo.log(baseSHA)), "|"); s != "Weg .weg/site.toml,"+rule404GonePath {
		t.Fatalf("commits = %s, want the removal in the reconcile commit", s)
	}
	rec := recorded(t, repo.eng)
	if !rec.has(EventStep, rule404GonePath+" (deleted)") {
		t.Errorf("no removal line names %s:\n%q", rule404GonePath, rec.texts(EventStep))
	}
}

// (b) GetDoc answers 404 but the API user may not list Server Script (403):
// the document may be hidden rather than deleted, so the file stays, and
// the warning names the missing list permission. A Custom Field row the
// site answers 404 for while Custom Field does not list stays in its file
// for the same reason.
func TestRule404KeepsWhenTheDocTypeDoesNotList(t *testing.T) {
	site := newFakeHistorySite(t)
	site.listStatus = map[string]int{"Server Script": http.StatusForbidden, "Custom Field": http.StatusForbidden}
	rowA := map[string]any{"name": "Lead-a", "dt": "Lead", "fieldname": "a"}
	rowB := map[string]any{"name": "Lead-b", "dt": "Lead", "fieldname": "b"}
	leadPath := "custom/custom_field/lead.json"
	repo, _ := newRule404Repo(t, site, entityAt(remote.EntityCustomField, "Lead", "Custom", leadPath,
		map[string]any{"doctype": "Lead", "custom_fields": []any{rowA, rowB}}))
	current := append(rule404Current(), entityAt(remote.EntityCustomField, "Lead", "Custom", leadPath,
		map[string]any{"doctype": "Lead", "custom_fields": []map[string]any{rowA}}))
	if err := repo.pull(deletionsUntil, current); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if !repo.inHead("HEAD", rule404GonePath) {
		t.Errorf("%s was removed although this API user cannot list Server Script", rule404GonePath)
	}
	want := map[string]any{"doctype": "Lead", "custom_fields": []any{rowA, rowB}}
	if s := repo.showDoc("HEAD", leadPath); s != exportedJSON(t, leadPath, want) {
		t.Errorf("%s =\n%s\nwant row b kept: Custom Field does not list", leadPath, s)
	}
	rec := recorded(t, repo.eng)
	for _, w := range []string{
		rule404GonePath + ": the site answers 404 for it, but this API user cannot list Server Script (HTTP 403), " +
			"so it may be hidden rather than deleted",
		leadPath + `: kept a row: Custom Field "Lead-b": the site answers 404 for it, ` +
			"but this API user cannot list Custom Field (HTTP 403)",
	} {
		if !rec.has(EventWarn, w) {
			t.Errorf("no warning %q:\n%q", w, rec.texts(EventWarn))
		}
	}
}

// (c) GetDoc answers 404 and so does the list: the site has no DocType
// Server Script at all (an app removed, a version without it). The file
// stays, and the warning names the absent DocType.
func TestRule404KeepsWhenTheDocTypeIsAbsent(t *testing.T) {
	site := newFakeHistorySite(t)
	site.listStatus = map[string]int{"Server Script": http.StatusNotFound}
	repo, _ := newRule404Repo(t, site)
	if err := repo.pull(deletionsUntil, rule404Current()); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if !repo.inHead("HEAD", rule404GonePath) {
		t.Errorf("%s was removed although the site has no DocType Server Script", rule404GonePath)
	}
	rec := recorded(t, repo.eng)
	if w := rule404GonePath + ": the site has no DocType Server Script"; !rec.has(EventWarn, w) {
		t.Errorf("no warning %q:\n%q", w, rec.texts(EventWarn))
	}
}

// (d) A Deleted Document row in the window names Gone, whose record
// answers 404 while Server Script does not list (403): the deletion is
// not replayed, and the skipped line says why.
func TestRule404SkipsADeletionTheDocTypeCannotConfirm(t *testing.T) {
	site := newFakeHistorySite(t)
	site.users = map[string]string{"alice@example.com": "Alice"}
	site.listStatus = map[string]int{"Server Script": http.StatusForbidden}
	repo, baseSHA := newRule404Repo(t, site)
	site.deleted = []map[string]string{trashRow("d1", "Server Script", "Gone", "alice@example.com",
		"2026-10-20 10:00:00.000000")}
	if err := repo.pull(deletionsUntil, rule404Current()); err != nil {
		t.Fatalf("pull: %v", err)
	}
	for _, c := range repo.log(baseSHA) {
		if c.author == "Alice" {
			t.Errorf("the deletion was replayed: %s %v", c.subject, c.files)
		}
	}
	if !repo.inHead("HEAD", rule404GonePath) {
		t.Errorf("%s was removed although this API user cannot list Server Script", rule404GonePath)
	}
	rec := recorded(t, repo.eng)
	w := `Server Script "Gone" (deleted by alice@example.com at 2026-10-20 10:00:00.000000): ` +
		"the site answers 404 for it, but this API user cannot list Server Script (HTTP 403)"
	if !rec.has(EventWarn, w) {
		t.Errorf("no skipped line %q:\n%q", w, rec.texts(EventWarn))
	}
}

// (e) While the pull fetches, Vanish is listed and then answers 404 when
// read, and Server Script lists: it was deleted while the pull ran. It is
// left out of what the fetch exports without marking the Server Script
// fetch incomplete, so Gone, deleted before the pull, still goes, and so
// does Vanish. A step says how many documents went that way. The scripts
// are in the Custom module, which syncs by default.
func TestRule404DeletedDuringTheFetch(t *testing.T) {
	sc := newScenario(t)
	sc.site.users = map[string]string{"bob@example.com": "Bob"}
	for _, name := range []string{"Calc", "Gone", "Vanish"} {
		doc := scriptDoc(name, "x = 1")
		doc["module"] = "Custom"
		sc.site.docs["Server Script/"+name] = doc
	}
	if err := sc.clone(CloneOptions{}); err != nil {
		t.Fatalf("clone: %v", err)
	}
	delete(sc.site.docs, "Server Script/Gone")
	sc.site.docStatus = map[string]int{"Server Script/Vanish": http.StatusNotFound}

	rec := &recorder{}
	if _, err := sc.pull(PullOptions{Events: rec}); err != nil {
		t.Fatalf("pull: %v", err)
	}
	for _, p := range []string{"custom/server_script/gone.json", "custom/server_script/vanish.json"} {
		if sc.git("ls-tree", "--name-only", "HEAD", "--", p) != "" {
			t.Errorf("%s is still committed", p)
		}
	}
	if p := "custom/server_script/calc.json"; sc.git("ls-tree", "--name-only", "HEAD", "--", p) == "" {
		t.Errorf("%s was removed", p)
	}
	if w := "Could not read"; rec.has(EventWarn, w) {
		t.Errorf("the fetch was marked incomplete:\n%q", rec.texts(EventWarn))
	}
	if s := `1 documents were deleted while the pull ran: Server Script "Vanish"`; !rec.has(EventStep, s) {
		t.Errorf("no step %q:\n%q", s, rec.texts(EventStep))
	}
}
