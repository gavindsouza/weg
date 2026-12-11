/*
Copyright © 2025 Gavin <me@gavv.in>

Sibling files (design decision 7, ADR 0013 decision 4): a document's script
and template fields are written next to its JSON, one file per field, and
the JSON keeps no copy. An empty field has no file.
*/
package pull

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/history"
	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

// siblingExcludes keeps the entity types the sibling scenario holds: Server
// Scripts, Reports and Print Formats.
const siblingExcludes = "doctype,custom_field,property_setter,client_script,workflow,notification," +
	"workspace,letter_head"

// The sibling scenario's export paths.
const (
	greetJSON   = "custom/server_script/greet.json"
	greetPy     = "custom/server_script/greet.py"
	oldJSON     = "custom/server_script/old.json"
	oldPy       = "custom/server_script/old.py"
	notesReport = "custom/report/open_notes/open_notes"
	invoicePF   = "custom/print_format/invoice_print"
)

// The Greet script through its history: created as greetV1, edited by Bob
// to greetV2 before the clone, by Dave to greetV3 after it, then emptied.
const (
	greetV1 = "a = 1\n"
	greetV2 = "def greet():\n\treturn \"hi\"  \n\n# end\n"
	greetV3 = "def greet():\n\treturn \"hello\"\n"
)

// nextDay is a site time on the day after the clone's history, and
// nextDayGit that time as a replayed commit carries it.
func nextDay(clock string) string    { return "2026-10-21 " + clock + ".000000" }
func nextDayGit(clock string) string { return "2026-10-21T" + clock + "+02:00" }

// siblingScript is a Server Script of the sibling scenario.
func siblingScript(name, script string, disabled int, owner, created, by, modified string) map[string]any {
	return map[string]any{
		"doctype": "Server Script", "name": name, "module": "Custom", "script_type": "API",
		"api_method": strings.ToLower(name), "script": script, "disabled": disabled,
		"owner": owner, "creation": siteTime(created), "modified": modified, "modified_by": by, "docstatus": 0,
	}
}

// newSiblingScenario serves a site with a Server Script edited twice, a
// Script Report with its three code fields, a Print Format with html and
// css, and a Server Script deleted before the clone. Its clock stands
// after that history, so the clone's window holds all of it.
func newSiblingScenario(t *testing.T) *scenario {
	t.Helper()
	sc := newScenario(t)
	s := sc.site
	s.clock = time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	s.users = map[string]string{
		"alice@example.com": "Alice", "bob@example.com": "Bob",
		"carol@example.com": "Carol", "dave@example.com": "Dave",
	}
	s.modules = []map[string]any{{"name": "Custom", "app_name": "frappe", "module_name": "Custom"}}
	old := siblingScript("Old", "old()\n", 0, "dave@example.com", "08:10:00", "dave@example.com", siteTime("08:10:00"))
	s.docs = map[string]map[string]any{
		"Server Script/Greet": siblingScript("Greet", greetV2, 1,
			"alice@example.com", "08:00:00", "carol@example.com", siteTime("10:00:00")),
		"Report/Open Notes": {
			"doctype": "Report", "name": "Open Notes", "report_name": "Open Notes", "ref_doctype": "Note",
			"is_standard": "No", "module": "Custom", "report_type": "Script Report", "disabled": 0,
			"report_script": "result = [1]\n", "javascript": "frappe.query_reports[\"Open Notes\"] = {};\n",
			"query": "select 1\n",
			"owner": "bob@example.com", "creation": siteTime("08:20:00"),
			"modified": siteTime("09:30:00"), "modified_by": "dave@example.com", "docstatus": 0,
		},
		"Print Format/Invoice Print": {
			"doctype": "Print Format", "name": "Invoice Print", "doc_type": "Note", "module": "Custom",
			"standard": "No", "print_format_type": "Jinja", "disabled": 0,
			"html": "<div>\n\t{{ doc.name }}\n</div>\n", "css": ".a { color: red; }\n",
			"owner": "carol@example.com", "creation": siteTime("08:30:00"),
			"modified": siteTime("09:45:00"), "modified_by": "alice@example.com", "docstatus": 0,
		},
	}
	s.versions = []remote.VersionRecord{
		kindsVersion(t, "v-greet-1", "Server Script", "Greet", "bob@example.com", "09:00:00",
			saved([]any{"script", greetV1, greetV2})),
		kindsVersion(t, "v-greet-2", "Server Script", "Greet", "carol@example.com", "10:00:00",
			saved([]any{"disabled", 0, 1})),
		kindsVersion(t, "v-report-1", "Report", "Open Notes", "dave@example.com", "09:30:00",
			saved([]any{"query", "select 0\n", "select 1\n"})),
		kindsVersion(t, "v-pf-1", "Print Format", "Invoice Print", "alice@example.com", "09:45:00",
			saved([]any{"css", ".a {}\n", ".a { color: red; }\n"})),
	}
	s.deleted = []map[string]string{startDeletion(t, "DEL-0001", "bob@example.com", "10:30:00", old)}
	return sc
}

// cloneSiblings clones the sibling scenario site.
func cloneSiblings(t *testing.T, sc *scenario) {
	t.Helper()
	err := Clone(t.Context(), []string{sc.site.srv.URL, sc.dir}, CloneOptions{
		APIKey: "key", APISecret: "secret", NonInteractive: true,
		Exclude: siblingExcludes, Runner: run.Exec{}, Events: &recorder{},
	})
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
}

// siblingHistory returns "<author> <author date> <content>" for each commit
// in rng that changes jsonPath or sibling, oldest first, the content being
// the sibling's at that commit, or "-" when it has none.
func siblingHistory(sc *scenario, rng, jsonPath, sibling string) []string {
	sc.t.Helper()
	var out []string
	log := sc.git("log", "--reverse", "--format=%H %an %aI", rng, "--", jsonPath, sibling)
	for line := range strings.SplitSeq(log, "\n") {
		sha, who, _ := strings.Cut(line, " ")
		content := "-"
		if sc.git("ls-tree", "--name-only", sha, "--", sibling) != "" {
			content = blob(sc.t, sc, sha+":"+sibling)
		}
		out = append(out, who+" "+strconv.Quote(content))
	}
	return out
}

// requireHistory fails the test unless got lists want.
func requireHistory(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// requireNoCodeInJSON fails the test when an entity file any commit
// reachable from HEAD adds or modifies holds a code field the registry
// declares for its type.
func requireNoCodeInJSON(t *testing.T, sc *scenario) {
	t.Helper()
	for _, c := range strings.Fields(sc.git("rev-list", "HEAD")) {
		out := sc.git("diff-tree", "--no-commit-id", "-r", "-m", "--root", "--name-status", c)
		for line := range strings.SplitSeq(out, "\n") {
			status, path, ok := strings.Cut(line, "\t")
			et, isEntity := history.EntityTypeOfPath(path)
			if !ok || !isEntity || (status != "A" && status != "M") {
				continue
			}
			var doc map[string]any
			if err := json.Unmarshal([]byte(sc.git("show", c+":"+path)), &doc); err != nil {
				t.Fatalf("commit %.7s: %s: %v", c, path, err)
			}
			def, _ := remote.Lookup(et)
			for _, cf := range def.CodeFields {
				if _, held := doc[cf.Field]; held {
					t.Errorf("commit %.7s: %s holds %q, which belongs in its sibling file", c, path, cf.Field)
				}
			}
		}
	}
}

// requireFile fails the test unless the file at rel at HEAD holds want
// byte for byte.
func requireFile(t *testing.T, sc *scenario, rel, want string) {
	t.Helper()
	if sc.git("ls-tree", "--name-only", "HEAD", "--", rel) == "" {
		t.Errorf("HEAD has no %s", rel)
		return
	}
	if got := blob(t, sc, "HEAD:"+rel); got != want {
		t.Errorf("%s at HEAD = %q, want %q", rel, got, want)
	}
}

// blob returns the exact bytes of the object rev names.
func blob(t *testing.T, sc *scenario, rev string) string {
	t.Helper()
	var out strings.Builder
	err := run.Exec{}.Run(t.Context(), run.Cmd{
		Name: "git", Args: []string{"cat-file", "blob", rev}, Dir: sc.dir, Stdout: &out,
	})
	if err != nil {
		t.Fatalf("git cat-file %s: %v", rev, err)
	}
	return out.String()
}

// A clone writes each script and template field as a sibling file of its
// document's JSON, in every replayed commit, and a pull keeps doing so: an
// edit on the site changes the sibling in a commit by its editor, and a
// field emptied on the site loses its file. A Report has three siblings, a
// Print Format two, and a deleted document's commit removes its siblings.
func TestSiblingFilesCloneAndPull(t *testing.T) {
	sc := newSiblingScenario(t)
	cloneSiblings(t, sc)
	t.Logf("clone:\n%s", sc.git("log", "--reverse", "--format=%an %aI %s", "--name-status"))

	// The JSON holds no copy, and the sibling holds the exact bytes.
	var greet map[string]any
	if err := json.Unmarshal([]byte(sc.git("show", "HEAD:"+greetJSON)), &greet); err != nil {
		t.Fatalf("%s: %v", greetJSON, err)
	}
	if v, held := greet["script"]; held {
		t.Errorf("%s holds script %q", greetJSON, v)
	}
	requireFile(t, sc, greetPy, greetV2)
	requireNoCodeInJSON(t, sc)

	// Every replayed commit of Greet holds that state's script.
	requireHistory(t, "clone commits of Greet", siblingHistory(sc, "HEAD", greetJSON, greetPy),
		"Alice "+gitTime("08:00:00")+" "+strconv.Quote(greetV1),
		"Bob "+gitTime("09:00:00")+" "+strconv.Quote(greetV2),
		"Carol "+gitTime("10:00:00")+" "+strconv.Quote(greetV2))

	// A Report has three siblings, a Print Format two.
	for suffix, want := range map[string]string{
		".py": "result = [1]\n", ".js": "frappe.query_reports[\"Open Notes\"] = {};\n", ".sql": "select 1\n",
	} {
		requireFile(t, sc, notesReport+suffix, want)
	}
	requireHistory(t, "clone commits of the Report's query",
		siblingHistory(sc, "HEAD", notesReport+".json", notesReport+".sql"),
		"Bob "+gitTime("08:20:00")+" "+strconv.Quote("select 0\n"),
		"Dave "+gitTime("09:30:00")+" "+strconv.Quote("select 1\n"))
	requireFile(t, sc, invoicePF+".html", "<div>\n\t{{ doc.name }}\n</div>\n")
	requireFile(t, sc, invoicePF+".css", ".a { color: red; }\n")
	requireHistory(t, "clone commits of the Print Format's css",
		siblingHistory(sc, "HEAD", invoicePF+".json", invoicePF+".css"),
		"Carol "+gitTime("08:30:00")+" "+strconv.Quote(".a {}\n"),
		"Alice "+gitTime("09:45:00")+" "+strconv.Quote(".a { color: red; }\n"))

	// The deleted script's commit removes its sibling with its JSON.
	requireHistory(t, "clone commits of Old", siblingHistory(sc, "HEAD", oldJSON, oldPy),
		"Dave "+gitTime("08:10:00")+" "+strconv.Quote("old()\n"),
		"Bob "+gitTime("10:30:00")+" "+strconv.Quote("-"))
	if out := sc.git("ls-tree", "--name-only", "HEAD", "--", oldJSON, oldPy); out != "" {
		t.Errorf("the deleted script's files are at HEAD: %s", out)
	}

	// After the clone, Carol enables Greet, Dave edits its script and Bob
	// empties it.
	cloneHead := sc.git("rev-parse", "HEAD")
	s := sc.site
	s.docs["Server Script/Greet"] = siblingScript("Greet", "", 0,
		"alice@example.com", "08:00:00", "bob@example.com", nextDay("10:00:00"))
	pv := func(name, owner, clock string, changed []any) remote.VersionRecord {
		v := kindsVersion(t, name, "Server Script", "Greet", owner, clock, saved(changed))
		v.Creation = nextDay(clock)
		return v
	}
	s.versions = append(s.versions,
		pv("v-greet-3", "carol@example.com", "08:30:00", []any{"disabled", 1, 0}),
		pv("v-greet-4", "dave@example.com", "09:00:00", []any{"script", greetV2, greetV3}),
		pv("v-greet-5", "bob@example.com", "10:00:00", []any{"script", greetV3, ""}))
	s.clock = time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)
	if _, err := sc.pull(PullOptions{}); err != nil {
		t.Fatalf("pull: %v", err)
	}
	t.Logf("pull:\n%s", sc.git("log", "--reverse", "--format=%an %aI %s", "--name-status", cloneHead+"..HEAD"))

	requireHistory(t, "pulled commits of Greet", siblingHistory(sc, cloneHead+"..HEAD", greetJSON, greetPy),
		"Carol "+nextDayGit("08:30:00")+" "+strconv.Quote(greetV2),
		"Dave "+nextDayGit("09:00:00")+" "+strconv.Quote(greetV3),
		"Bob "+nextDayGit("10:00:00")+" "+strconv.Quote("-"))
	bobs := sc.git("log", "-1", "--format=%H", "--author=Bob", cloneHead+"..HEAD")
	if got := sc.git("diff-tree", "--no-commit-id", "-r", "--name-status", bobs, "--", greetPy); got != "D\t"+greetPy {
		t.Errorf("Bob's commit changes %s as %q, want it removed", greetPy, got)
	}
	requireNoCodeInJSON(t, sc)
}

// A clone commits everything it writes: no file is left untracked for the
// user to commit or ignore.
func TestCloneLeavesNoUntrackedFiles(t *testing.T) {
	sc := newScenario(t)
	sc.site.docs["Server Script/Calc"] = scriptDoc("Calc", "x = 1")
	if err := sc.clone(CloneOptions{}); err != nil {
		t.Fatalf("clone: %v", err)
	}
	if out := sc.git("status", "--porcelain", "--untracked-files=all"); out != "" {
		t.Errorf("git status after the clone:\n%s", out)
	}
}

// docFiles returns the export path of a document and its sibling files'.
func docFiles(path string) []string {
	et, _ := history.EntityTypeOfPath(path)
	return append([]string{path}, export.SiblingPaths(et, path)...)
}

// assembleAt returns the document exported at path in commit rev of the
// repository at dir (path relative to dir): its JSON with its sibling files
// folded back in.
func assembleAt(t *testing.T, dir, rev, path string) map[string]any {
	t.Helper()
	et, _ := history.EntityTypeOfPath(path)
	doc, err := export.Assemble(et, path, func(p string) ([]byte, bool) {
		var out bytes.Buffer
		err := run.Exec{}.Run(t.Context(), run.Cmd{
			Name: "git", Args: []string{"cat-file", "blob", rev + ":./" + p}, Dir: dir, Stdout: &out,
		})
		return out.Bytes(), err == nil
	})
	if err != nil {
		t.Fatalf("%s at %s: %v", path, rev, err)
	}
	return doc
}

// withoutEmptyCode returns doc as its sibling files and JSON give it back:
// a code field that is empty has no file, so it is absent.
func withoutEmptyCode(path string, doc map[string]any) map[string]any {
	et, _ := history.EntityTypeOfPath(path)
	def, _ := remote.Lookup(et)
	out := maps.Clone(doc)
	for _, cf := range def.CodeFields {
		if s, _ := out[cf.Field].(string); s == "" {
			delete(out, cf.Field)
		}
	}
	return out
}

// showDoc returns the document at path in rev, its sibling files folded
// back in, as the export's JSON encodes it.
func (r *historyRepo) showDoc(rev, path string) string {
	r.t.Helper()
	return marshalExport(r.t, assembleAt(r.t, r.dir, rev, path))
}

// exportedJSON is doc at path as showDoc reads it back: an empty code field
// has no sibling file, so it is absent.
func exportedJSON(t *testing.T, path string, doc map[string]any) string {
	t.Helper()
	return marshalExport(t, withoutEmptyCode(path, doc))
}

// readDoc returns the document at the slash path rel in the export's
// working tree, its sibling files folded back in.
func (sc *scenario) readDoc(rel string) map[string]any {
	sc.t.Helper()
	et, _ := history.EntityTypeOfPath(rel)
	doc, err := export.Assemble(et, rel, func(p string) ([]byte, bool) {
		b, err := os.ReadFile(filepath.Join(sc.dir, filepath.FromSlash(p)))
		return b, err == nil
	})
	if err != nil {
		sc.t.Fatal(err)
	}
	return doc
}
