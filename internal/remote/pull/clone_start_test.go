/*
Copyright © 2025 Gavin <me@gavv.in>

The state a clone starts each document from (ADR 0012, decision 7): its
current state with the replayed changes undone, or for a document deleted
inside the window, its Deleted Document data with them undone. Every
replayed commit then holds a whole document.
*/
package pull

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/export"
	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

// cloneStartExcludes keeps the entity types the clone start scenario holds:
// Server Scripts, Client Scripts, Custom Fields and Reports.
const cloneStartExcludes = "doctype,property_setter,print_format,workflow,notification,workspace,letter_head"

// The documents of the clone start scenario, all filed under Custom (the
// module of the DocType Note they belong to, or their own).
var (
	calcStartPath  = export.FilePath(remote.EntityServerScript, "Calc", "Custom")
	againStartPath = export.FilePath(remote.EntityServerScript, "Again", "Custom")
	quietStartPath = export.FilePath(remote.EntityClientScript, "Quiet", "Custom")
	goneStartPath  = export.FilePath(remote.EntityClientScript, "Gone", "Custom")
	noteFieldsPath = export.FilePath(remote.EntityCustomField, "Note", "Custom")
	reportPath     = export.FilePath(remote.EntityReport, "Open Notes", "Custom")
)

// startScript is a Server Script of the scenario, saved last at modified by
// modifiedBy.
func startScript(
	name, script, apiMethod string, disabled int, owner, created, modifiedBy, modified string,
) map[string]any {
	return map[string]any{
		"doctype": "Server Script", "name": name, "module": "Custom", "script_type": "API",
		"api_method": apiMethod, "script": script, "disabled": disabled, "allow_guest": 0,
		"owner": owner, "creation": siteTime(created), "modified": siteTime(modified), "modified_by": modifiedBy,
		"docstatus": 0,
	}
}

// startClientScript is a Client Script of the scenario on the DocType Note.
func startClientScript(name, script string, enabled int, owner, created, modifiedBy, modified string) map[string]any {
	return map[string]any{
		"doctype": "Client Script", "name": name, "dt": "Note", "module": "Custom", "view": "Form",
		"enabled": enabled, "script": script,
		"owner": owner, "creation": siteTime(created), "modified": siteTime(modified), "modified_by": modifiedBy,
		"docstatus": 0,
	}
}

// noteField is a Custom Field row on the DocType Note.
func noteField(fieldname, label string, reqd int, owner, created, modified string) map[string]any {
	return map[string]any{
		"doctype": "Custom Field", "name": "Note-" + fieldname, "dt": "Note", "module": "Custom",
		"fieldname": fieldname, "label": label, "fieldtype": "Data", "reqd": reqd, "is_system_generated": 0,
		"owner": owner, "creation": siteTime(created), "modified": siteTime(modified), "modified_by": owner,
		"docstatus": 0,
	}
}

// reportColumn is a row of a Report's columns table.
func noteColumn(name string, idx int, fieldname string, width int) map[string]any {
	return map[string]any{
		"doctype": "Report Column", "name": name, "parent": "Open Notes", "parentfield": "columns",
		"parenttype": "Report", "idx": idx, "fieldname": fieldname, "label": strings.ToUpper(fieldname),
		"fieldtype": "Data", "width": width,
	}
}

// startDeletion is a Deleted Document row: owner deleted doc at clock.
func startDeletion(t *testing.T, name, owner, clock string, doc map[string]any) map[string]string {
	t.Helper()
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"name": name, "deleted_doctype": mustString(doc["doctype"]), "deleted_name": mustString(doc["name"]),
		"owner": owner, "creation": siteTime(clock), "data": string(data),
	}
}

// newCloneStartSite serves the scenario: a Server Script edited three
// times, a Client Script never edited, a Custom Field edited twice, a
// Report whose columns change, a Client Script edited twice and deleted,
// and a Server Script deleted and created again under its name. It returns
// the final state of every exported document, by export path.
func newCloneStartSite(t *testing.T) (*scenario, map[string]map[string]any) {
	t.Helper()
	sc := newScenario(t)
	s := sc.site
	s.users = map[string]string{
		"alice@example.com": "Alice", "bob@example.com": "Bob",
		"carol@example.com": "Carol", "dave@example.com": "Dave",
	}
	s.modules = []map[string]any{{"name": "Custom", "app_name": "frappe", "module_name": "Custom"}}

	calc := startScript("Calc", "x = 2", "calc2", 1, "alice@example.com", "08:00:00", "dave@example.com", "11:00:00")
	quiet := startClientScript("Quiet", "quiet()", 1, "carol@example.com", "08:30:00", "carol@example.com", "08:30:00")
	priority := noteField("priority", "Priority", 1, "alice@example.com", "08:15:00", "10:30:00")
	colour := noteField("colour", "Colour", 0, "bob@example.com", "08:16:00", "08:16:00")
	report := map[string]any{
		"doctype": "Report", "name": "Open Notes", "report_name": "Open Notes", "ref_doctype": "Note",
		"is_standard": "No", "module": "Custom", "report_type": "Report Builder", "disabled": 0,
		"columns": []any{noteColumn("col-a", 1, "title", 150), noteColumn("col-b", 2, "status", 80)},
		"owner":   "bob@example.com", "creation": siteTime("08:45:00"),
		"modified": siteTime("11:45:00"), "modified_by": "carol@example.com", "docstatus": 0,
	}
	gone := startClientScript("Gone", "b()", 0, "dave@example.com", "08:20:00", "bob@example.com", "09:40:00")
	againBefore := startScript("Again", "x = 2", "again", 0, "alice@example.com", "08:05:00",
		"bob@example.com", "09:05:00")
	again := startScript("Again", "y = 2", "again", 0, "dave@example.com", "13:00:00", "alice@example.com", "14:00:00")

	s.docs = map[string]map[string]any{
		"DocType/Note":               {"name": "Note", "module": "Custom"},
		"Server Script/Calc":         calc,
		"Server Script/Again":        again,
		"Client Script/Quiet":        quiet,
		"Custom Field/Note-priority": priority,
		"Custom Field/Note-colour":   colour,
		"Report/Open Notes":          report,
	}
	cv := func(name, doctype, docname, owner, clock string, diff map[string]any) remote.VersionRecord {
		return kindsVersion(t, name, doctype, docname, owner, clock, diff)
	}
	s.versions = []remote.VersionRecord{
		cv("v-calc-1", "Server Script", "Calc", "bob@example.com", "09:00:00", saved([]any{"script", "x = 1", "x = 2"})),
		cv("v-calc-2", "Server Script", "Calc", "carol@example.com", "10:00:00", saved([]any{"disabled", 0, 1})),
		cv("v-calc-3", "Server Script", "Calc", "dave@example.com", "11:00:00",
			saved([]any{"api_method", "calc", "calc2"})),
		cv("v-again-1", "Server Script", "Again", "bob@example.com", "09:05:00", saved([]any{"script", "x = 1", "x = 2"})),
		cv("v-again-2", "Server Script", "Again", "alice@example.com", "14:00:00",
			saved([]any{"script", "y = 1", "y = 2"})),
		cv("v-gone-1", "Client Script", "Gone", "alice@example.com", "09:20:00", saved([]any{"script", "a()", "b()"})),
		cv("v-gone-2", "Client Script", "Gone", "bob@example.com", "09:40:00", saved([]any{"enabled", 1, 0})),
		cv("v-cf-1", "Custom Field", "Note-priority", "bob@example.com", "09:30:00",
			saved([]any{"label", "Prio", "Priority"})),
		cv("v-cf-2", "Custom Field", "Note-priority", "carol@example.com", "10:30:00", saved([]any{"reqd", 0, 1})),
		cv("v-report-1", "Report", "Open Notes", "alice@example.com", "09:45:00",
			rows("added", []any{"columns", noteColumn("col-b", 3, "status", 80)})),
		cv("v-report-2", "Report", "Open Notes", "bob@example.com", "10:45:00",
			rows("row_changed", []any{"columns", 0, "col-a", []any{[]any{"width", 100, 150}}})),
		cv("v-report-3", "Report", "Open Notes", "carol@example.com", "11:45:00",
			rows("removed", []any{"columns", noteColumn("col-c", 2, "owner", 120)})),
	}
	s.deleted = []map[string]string{
		startDeletion(t, "DEL-0001", "carol@example.com", "10:10:00", gone),
		startDeletion(t, "DEL-0002", "carol@example.com", "12:00:00", againBefore),
	}
	final := map[string]map[string]any{
		calcStartPath:  calc,
		againStartPath: again,
		quietStartPath: quiet,
		goneStartPath:  gone,
		reportPath:     report,
		noteFieldsPath: {"doctype": "Note", "custom_fields": []any{priority, colour}},
	}
	return sc, final
}

// cloneStart clones the scenario site with the entity types it holds.
func cloneStart(t *testing.T, sc *scenario) {
	t.Helper()
	err := Clone(t.Context(), []string{sc.site.srv.URL, sc.dir}, CloneOptions{
		APIKey: "key", APISecret: "secret", NonInteractive: true,
		Exclude: cloneStartExcludes, Runner: run.Exec{}, Events: &recorder{},
	})
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	t.Logf("git log:\n%s", sc.git("log", "--reverse", "--format=%an %ad %s", "--date=iso-strict", "--name-status"))
}

// A clone's every commit holds whole documents: a document edited several
// times, one never edited, Custom Field rows, a Report whose columns change,
// a document deleted inside the window (from its Deleted Document data) and
// one deleted and created again. Each document starts with a create commit
// by its owner at its creation.
func TestCloneStartsFromWholeDocuments(t *testing.T) {
	sc, final := newCloneStartSite(t)
	cloneStart(t, sc)

	requireWholeDocuments(t, sc.dir, final)

	// Each document's first commit is its create, by its owner at its
	// creation.
	for path, owner := range map[string]string{
		calcStartPath: "Alice 08:00:00", quietStartPath: "Carol 08:30:00", goneStartPath: "Dave 08:20:00",
		reportPath: "Bob 08:45:00", againStartPath: "Alice 08:05:00", noteFieldsPath: "Alice 08:15:00",
	} {
		author, clock, _ := strings.Cut(owner, " ")
		first := sc.git("log", "--reverse", "--format=%an %aI", "--", path)
		if got, _, _ := strings.Cut(first, "\n"); got != author+" "+gitTime(clock) {
			t.Errorf("%s: first commit %q, want the create by %s at %s", path, got, author, gitTime(clock))
		}
	}
	// A create holds the document as its end state with every change of
	// its lifecycle undone, saved on insert by its owner: Calc as now,
	// the deleted Client Script as its Deleted Document data, and the
	// first Again as the data its deletion left.
	requireFirst(t, sc, calcStartPath, startScript("Calc", "x = 1", "calc", 0,
		"alice@example.com", "08:00:00", "alice@example.com", "08:00:00"))
	requireFirst(t, sc, goneStartPath, startClientScript("Gone", "a()", 1,
		"dave@example.com", "08:20:00", "dave@example.com", "08:20:00"))
	requireFirst(t, sc, againStartPath, startScript("Again", "x = 1", "again", 0,
		"alice@example.com", "08:05:00", "alice@example.com", "08:05:00"))
	// The Custom Field rows each have their create commit.
	requireLog(t, sc, noteFieldsPath,
		"Alice "+gitTime("08:15:00")+" A",
		"Bob "+gitTime("08:16:00")+" M",
		"Bob "+gitTime("09:30:00")+" M",
		"Carol "+gitTime("10:30:00")+" M")

	// The deleted Client Script lives at its module's path, from its
	// create to its deletion, and is gone at HEAD.
	requireLog(t, sc, goneStartPath,
		"Dave "+gitTime("08:20:00")+" A",
		"Alice "+gitTime("09:20:00")+" M",
		"Bob "+gitTime("09:40:00")+" M",
		"Carol "+gitTime("10:10:00")+" D")
	if out := sc.git("log", "--format=%h", "--", "_"); out != "" {
		t.Errorf("commits under _/:\n%s", out)
	}
	if out := sc.git("ls-tree", "HEAD", "--", goneStartPath); out != "" {
		t.Errorf("%s is still at HEAD: %s", goneStartPath, out)
	}

	// The Server Script deleted and created again shows both lifecycles.
	requireLog(t, sc, againStartPath,
		"Alice "+gitTime("08:05:00")+" A",
		"Bob "+gitTime("09:05:00")+" M",
		"Carol "+gitTime("12:00:00")+" D",
		"Dave "+gitTime("13:00:00")+" A",
		"Alice "+gitTime("14:00:00")+" M")
}

// requireFirst fails the test unless the first commit that writes path
// holds doc there, with its sibling files.
func requireFirst(t *testing.T, sc *scenario, path string, doc map[string]any) {
	t.Helper()
	first, _, _ := strings.Cut(sc.git("log", "--reverse", "--format=%H", "--", path), "\n")
	got, want := assembleAt(t, sc.dir, first, path), withoutEmptyCode(path, doc)
	if g, w := marshalExport(t, got), marshalExport(t, want); g != w {
		t.Errorf("%s at its create:\n%s\nwant:\n%s", path, g, w)
	}
}

// requireLog fails the test unless the commits that change the document at
// path or its sibling files are, oldest first, "<author> <author date>
// <status>" as want lists them, the status being the first file's.
func requireLog(t *testing.T, sc *scenario, path string, want ...string) {
	t.Helper()
	args := append([]string{"log", "--reverse", "--format=%x00%an %aI", "--name-status", "--"}, docFiles(path)...)
	out := sc.git(args...)
	var got []string
	for _, entry := range strings.Split(out, "\x00")[1:] {
		head, files, _ := strings.Cut(strings.TrimSpace(entry), "\n")
		status, _, _ := strings.Cut(strings.TrimSpace(files), "\t")
		got = append(got, fmt.Sprintf("%s %s", head, status))
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("commits of %s:\n%s\nwant:\n%s", path, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
