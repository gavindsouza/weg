/*
Copyright © 2025 Gavin <me@gavv.in>

Scenarios for how a pull reads the values a Version records: Frappe
formats them by fieldtype (ADR 0012 decision 8, ADR 0013 decision 6), so
text gets its newlines back, code and JSON keep their bytes, formatted
values wait for the document's last commit, and an Int recorded as a
string is a number again.
*/
package pull

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/export"
	remote "github.com/gavindsouza/weg/internal/remote/site"
)

// Each fieldtype class replays as the decoding rules give it.
func TestPullDecodesVersionValues(t *testing.T) {
	t.Run("text", testDecodeText)
	t.Run("code", testDecodeCode)
	t.Run("html_and_json", testDecodeHTMLAndJSON)
	t.Run("select", testDecodeSelect)
	t.Run("int", testDecodeInt)
	t.Run("unreadable_meta", testDecodeUnreadableMeta)
}

// committedValue is the value of field in the file at path as commit c
// holds it: in the row named row of the rows under rowsKey, or in the
// document itself when rowsKey is empty.
func committedValue(t *testing.T, repo *historyRepo, c loggedCommit, path, rowsKey, row, field string) any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(repo.show(c.sha, path)), &doc); err != nil {
		t.Fatalf("%s at %s: %v", path, c.sha, err)
	}
	if rowsKey == "" {
		return doc[field]
	}
	rows, _ := doc[rowsKey].([]any)
	for _, r := range rows {
		if m, ok := r.(map[string]any); ok && m["name"] == row {
			return m[field]
		}
	}
	t.Fatalf("%s at %s has no row %s", path, c.sha, row)
	return nil
}

// checkValue fails the test unless commit c holds want, exactly, in field.
func checkValue(t *testing.T, repo *historyRepo, c loggedCommit, path, rowsKey, row, field string, want any) {
	t.Helper()
	got := committedValue(t, repo, c, path, rowsKey, row, field)
	if s, ok := got.(string); ok {
		t.Logf("%s by %s: %s = %q", path, c.author, field, s)
	} else {
		t.Logf("%s by %s: %s = %v", path, c.author, field, got)
	}
	if got != want {
		t.Errorf("%s by %s: %s = %#v, want %#v", path, c.author, field, got, want)
	}
}

// customFieldRow is a Custom Field of the DocType Subscription.
func customFieldRow(name, description, owner, clock string) map[string]any {
	return map[string]any{
		"doctype": "Custom Field", "name": name, "dt": "Subscription", "fieldname": strings.ToLower(name),
		"fieldtype": "Data", "description": description,
		"owner": owner, "creation": siteTime(clock), "modified": siteTime(clock), "modified_by": owner,
	}
}

// subscriptionFields is the Custom Field file of Subscription holding rows.
func subscriptionFields(path string, rows ...map[string]any) remote.Entity {
	list := make([]any, len(rows))
	for i, r := range rows {
		list[i] = r
	}
	return entityAt(remote.EntityCustomField, "Subscription", "Accounts", path,
		map[string]any{"doctype": "Subscription", "custom_fields": list})
}

// A Text field's newlines come back from the <br> Frappe records them as,
// forward for an edited row and backward for a row created in the window.
func testDecodeText(t *testing.T) {
	site := newKindsSite(t)
	path := export.FilePath(remote.EntityCustomField, "Subscription", "Accounts")
	plan := customFieldRow("Plan", "one line", "admin@example.com", "06:00:00")
	notes := customFieldRow("Notes", "p\nq\nr", "carol@example.com", "11:00:00")
	notes["modified"], notes["modified_by"] = siteTime("12:00:00"), "dave@example.com"
	site.versions = []remote.VersionRecord{
		kindsVersion(t, "v1", "Custom Field", "Plan", "alice@example.com", "09:00:00",
			saved([]any{"description", "one line", "a<br>b"})),
		kindsVersion(t, "v2", "Custom Field", "Plan", "bob@example.com", "10:00:00",
			saved([]any{"description", "a<br>b", "a<br>b<br>c"})),
		kindsVersion(t, "v3", "Custom Field", "Notes", "dave@example.com", "12:00:00",
			saved([]any{"description", "p<br>q", "p<br>q<br>r"})),
	}
	planNow := edited(plan, "bob@example.com", "10:00:00", "description", "a\nb\nc")
	repo, got := pullKinds(t, site,
		[]remote.Entity{subscriptionFields(path, plan)},
		[]remote.Entity{subscriptionFields(path, planNow, notes)})

	checkTimeline(t, got,
		"Alice "+gitTime("09:00:00")+" "+path,
		"Bob "+gitTime("10:00:00")+" "+path,
		"Carol "+gitTime("11:00:00")+" "+path,
		"Dave "+gitTime("12:00:00")+" "+path,
		reconcile())
	checkValue(t, repo, got[0], path, "custom_fields", "Plan", "description", "a\nb")
	checkValue(t, repo, got[1], path, "custom_fields", "Plan", "description", "a\nb\nc")
	checkValue(t, repo, got[2], path, "custom_fields", "Notes", "description", "p\nq")
	checkValue(t, repo, got[3], path, "custom_fields", "Notes", "description", "p\nq\nr")
}

// A Code field is recorded as stored: tabs, trailing spaces, blank lines
// and a literal <br> on one line all replay byte for byte.
func testDecodeCode(t *testing.T) {
	site := newKindsSite(t)
	calc := committedCalc()
	code := "def calc(doc):\n\tif doc.total:   \n\n\n\t\treturn 1\t\n"
	oneLine := `frappe.msgprint("a<br>b")`
	now := edited(calc, "carol@example.com", "11:00:00", "script", oneLine, "disabled", 1)
	site.versions = []remote.VersionRecord{
		kindsVersion(t, "v1", "Server Script", "Calc", "alice@example.com", "09:00:00",
			saved([]any{"script", "x = 1", code})),
		kindsVersion(t, "v2", "Server Script", "Calc", "bob@example.com", "10:00:00",
			saved([]any{"script", code, oneLine})),
		kindsVersion(t, "v3", "Server Script", "Calc", "carol@example.com", "11:00:00",
			saved([]any{"disabled", 0, 1})),
	}
	repo, got := pullKinds(t, site,
		[]remote.Entity{entityAt(remote.EntityServerScript, "Calc", "Projects", calcPath, calc)},
		[]remote.Entity{entityAt(remote.EntityServerScript, "Calc", "Projects", calcPath, now)})

	checkTimeline(t, got,
		"Alice "+gitTime("09:00:00")+" "+calcPath,
		"Bob "+gitTime("10:00:00")+" "+calcPath,
		"Carol "+gitTime("11:00:00")+" "+calcPath,
		reconcile())
	checkValue(t, repo, got[0], calcPath, "", "", "script", code)
	checkValue(t, repo, got[1], calcPath, "", "", "script", oneLine)
}

// rawDoc is a document of doctype named name, filed under Accounts, as
// committed before the window.
func rawDoc(doctype, name string, kv ...any) map[string]any {
	doc := map[string]any{
		"doctype": doctype, "name": name,
		"owner": "admin@example.com", "creation": "2026-01-01 09:00:00.000000",
		"modified": "2026-10-01 10:00:00.000000", "modified_by": "admin@example.com",
	}
	return copyDoc(doc, kv...)
}

// Print Format html and Report json (Code), Letter Head content (HTML
// Editor) and Workflow workflow_data (JSON) are recorded as stored.
func testDecodeHTMLAndJSON(t *testing.T) {
	site := newKindsSite(t)
	html := "<div class=\"inv\">\n\t{{ doc.name }}  \n\n</div>\n"
	reportJSON := "{\n  \"columns\": [],\n\t\"note\": \"a<br>b\"\n}"
	content := "<p>Main<br>Street</p>"
	flow := `[{"type":"state","text":"a<br>b"}]`
	type doc struct {
		et              remote.EntityType
		doctype, name   string
		field, from, to string
		toggle          string
		data            map[string]any
	}
	docs := []doc{
		{
			et: remote.EntityPrintFormat, doctype: "Print Format", name: "Invoice Print", field: "html",
			from: "<div></div>", to: html, toggle: "disabled",
		},
		{
			et: remote.EntityReport, doctype: "Report", name: "Sales Summary", field: "json",
			from: "{}", to: reportJSON, toggle: "disabled",
		},
		{
			et: remote.EntityLetterHead, doctype: "Letter Head", name: "Main", field: "content",
			from: "<p>Main</p>", to: content, toggle: "disabled",
		},
		{
			et: remote.EntityWorkflow, doctype: "Workflow", name: "Order Approval", field: "workflow_data",
			from: "[]", to: flow, toggle: "is_active",
		},
	}
	authors := []string{"alice@example.com", "bob@example.com"}
	var base, current []remote.Entity
	var paths []string
	for i := range docs {
		d := &docs[i]
		d.data = rawDoc(d.doctype, d.name, d.field, d.from, d.toggle, 0)
		path := export.FilePath(d.et, d.name, "Accounts")
		paths = append(paths, path)
		edit := siteClock(2 * i)
		toggle := siteClock(2*i + 1)
		site.versions = append(site.versions,
			kindsVersion(t, "v"+edit, d.doctype, d.name, authors[0], edit, saved([]any{d.field, d.from, d.to})),
			kindsVersion(t, "v"+toggle, d.doctype, d.name, authors[1], toggle, saved([]any{d.toggle, 0, 1})))
		base = append(base, entityAt(d.et, d.name, "Accounts", path, d.data))
		now := edited(d.data, authors[1], toggle, d.field, d.to, d.toggle, 1)
		current = append(current, entityAt(d.et, d.name, "Accounts", path, now))
	}
	repo, got := pullKinds(t, site, base, current)

	if len(got) != 2*len(docs)+1 {
		t.Fatalf("got %d commits, want %d", len(got), 2*len(docs)+1)
	}
	for i, d := range docs {
		checkValue(t, repo, got[2*i], paths[i], "", "", d.field, d.to)
		checkValue(t, repo, got[2*i], paths[i], "", "", d.toggle, float64(0))
	}
}

// siteClock is the clock of the n-th change of testDecodeHTMLAndJSON, half
// an hour apart from 09:00.
func siteClock(n int) string {
	return []string{
		"09:00:00", "09:30:00", "10:00:00", "10:30:00", "11:00:00", "11:30:00", "12:00:00", "12:30:00",
	}[n]
}

// A Select value is recorded translated into the saving user's language,
// so a commit before the document's last keeps the earlier value; the
// last commit takes the document as it is now.
func testDecodeSelect(t *testing.T) {
	site := newKindsSite(t)
	path := clientScriptPath("Banner")
	banner := clientScript("Banner", "a()", "carol@example.com", "06:00:00")
	banner["view"] = "Form"
	now := edited(banner, "bob@example.com", "10:00:00", "view", "List", "script", "b()", "enabled", 0)
	site.versions = []remote.VersionRecord{
		kindsVersion(t, "v1", "Client Script", "Banner", "alice@example.com", "09:00:00",
			saved([]any{"view", "Formulaire", "Liste"}, []any{"script", "a()", "b()"})),
		kindsVersion(t, "v2", "Client Script", "Banner", "bob@example.com", "10:00:00",
			saved([]any{"enabled", 1, 0})),
	}
	repo, got := pullKinds(t, site,
		[]remote.Entity{entityAt(remote.EntityClientScript, "Banner", "Projects", path, banner)},
		[]remote.Entity{entityAt(remote.EntityClientScript, "Banner", "Projects", path, now)})

	checkTimeline(t, got,
		"Alice "+gitTime("09:00:00")+" "+path,
		"Bob "+gitTime("10:00:00")+" "+path,
		reconcile())
	checkHolds(t, repo, got[0], path, copyDoc(banner, "script", "b()"))
	checkHolds(t, repo, got[1], path, now)
}

// An Int is recorded as its digits; it replays as a number.
func testDecodeInt(t *testing.T) {
	site := newKindsSite(t)
	calc := copyDoc(committedCalc(), "rate_limit_count", 0)
	now := edited(calc, "bob@example.com", "10:00:00", "rate_limit_count", 3, "disabled", 1)
	site.versions = []remote.VersionRecord{
		kindsVersion(t, "v1", "Server Script", "Calc", "alice@example.com", "09:00:00",
			saved([]any{"rate_limit_count", 0, "3"})),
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
	checkValue(t, repo, got[0], calcPath, "", "", "rate_limit_count", float64(3))
}

// When the site does not answer a doctype's field meta, the pull warns once
// for that doctype and its Versions change no field in a commit before the
// document's last: which values Frappe formatted is unknown.
func testDecodeUnreadableMeta(t *testing.T) {
	site := newKindsSite(t)
	site.metaStatus = map[string]int{"Server Script": 403}
	calc := committedCalc()
	now := edited(calc, "carol@example.com", "11:00:00", "script", "x = 3", "disabled", 1)
	site.versions = []remote.VersionRecord{
		kindsVersion(t, "v1", "Server Script", "Calc", "alice@example.com", "09:00:00",
			saved([]any{"script", "x = 1", "x = 2"})),
		kindsVersion(t, "v2", "Server Script", "Calc", "bob@example.com", "10:00:00",
			saved([]any{"script", "x = 2", "x = 3"})),
		kindsVersion(t, "v3", "Server Script", "Calc", "carol@example.com", "11:00:00",
			saved([]any{"disabled", 0, 1})),
	}
	repo, got := pullKinds(t, site,
		[]remote.Entity{entityAt(remote.EntityServerScript, "Calc", "Projects", calcPath, calc)},
		[]remote.Entity{entityAt(remote.EntityServerScript, "Calc", "Projects", calcPath, now)})

	checkTimeline(t, got,
		"Carol "+gitTime("11:00:00")+" "+calcPath,
		reconcile())
	checkHolds(t, repo, got[0], calcPath, now)
	warns := recorded(t, repo.eng).texts(EventWarn)
	if len(warns) != 1 || !strings.HasPrefix(warns[0], "Could not read the field types of Server Script") ||
		!strings.HasSuffix(warns[0], "formatted fields are carried by the reconcile commit") {
		t.Errorf("warnings: %q", warns)
	}
	if n := site.metaCalls.Load(); n != 1 {
		t.Errorf("the field meta of Server Script was asked for %d times, want once", n)
	}
}
