package history

import (
	"strings"
	"testing"
)

// A Version's agent and impersonation context give provisional trailers;
// any other data gives none.
func TestVersionTrailers(t *testing.T) {
	tests := []struct{ data, want string }{
		{``, ""},
		{`not json`, ""},
		{`{"changed":[["x",1,2]],"data_import":null,"updater_reference":null}`, ""},
		{`{"agent":{"name":"weg","via":"API"}}`, "\n\nAgent: weg via API"},
		{`{"agent":{"name":"weg/2.0.0 (cli; linux)"}}`, "\n\nAgent: weg/2.0.0 (cli; linux)"},
		{`{"agent":{"name":""}}`, ""},
		{`{"agent":"weg"}`, ""},
		{`{"impersonated_by":"admin@example.com"}`, "\n\nImpersonated-By: admin@example.com"},
		{`{"agent":{"name":"weg","via":"API"},"impersonated_by":"a@b.c"}`, "\n\nAgent: weg via API\nImpersonated-By: a@b.c"},
		{`{"agent":{"name":"evil\n\nSigned-off-by: x","via":"API"}}`, "\n\nAgent: evil Signed-off-by: x via API"},
	}
	for _, tt := range tests {
		if got := versionTrailers(tt.data); got != tt.want {
			t.Errorf("versionTrailers(%q) = %q, want %q", tt.data, got, tt.want)
		}
	}
}

// An insert Version commits as a create with its trailer; a diff that only
// adds rows is an update.
func TestGenerateCommitMessageKinds(t *testing.T) {
	insert := HistoryEntry{
		DocName: "Greeter", Action: "create", EntityType: "client_script",
		VersionData: `{"agent":{"name":"weg","via":"API"}}`, EntityData: map[string]any{"dt": "Project"},
	}
	if got, want := generateCommitMessage(insert), "feat(Project): add Greeter\n\nAgent: weg via API"; got != want {
		t.Errorf("insert: %q, want %q", got, want)
	}
	rowsAdded := HistoryEntry{
		DocName: "Approval", EntityType: "workflow", EntityData: map[string]any{"document_type": "Sales Order"},
		VersionData: `{"added":[["states",{"name":"s4"}]],"changed":[],"removed":[],"row_changed":[]}`,
	}
	if got := generateCommitMessage(rowsAdded); got != "chore(Sales Order): add 1 state" {
		t.Errorf("rows added: %q", got)
	}
}

// A committed Flow file keeps no row names, so a Version's removed row is
// matched by its fields there: the first equal row goes, row metadata and
// idx aside. A named table still matches by name only, and an added row
// replaces the nameless row it equals.
func TestRowsWithoutNamesMatchByFields(t *testing.T) {
	committed := func() []any {
		return []any{
			map[string]any{"idx": float64(1), "tool": "count_users", "doctype": "Flow Agent Tool"},
			map[string]any{"idx": float64(2), "tool": "echo_text", "doctype": "Flow Agent Tool"},
			map[string]any{"idx": float64(3), "tool": "echo_text", "doctype": "Flow Agent Tool"},
		}
	}
	removed := map[string]any{
		"name": "tr-9", "parent": "Helper", "parenttype": "Flow Agent", "parentfield": "tools",
		"owner": "a@example.com", "creation": "x", "modified": "y", "modified_by": "a@example.com",
		"docstatus": float64(0), "idx": float64(1), "tool": "echo_text", "doctype": "Flow Agent Tool",
	}
	got := removeRowFromTable(committed(), removed)
	if tools := toolsOf(got); tools != "count_users,echo_text" {
		t.Errorf("after removing one echo_text row: %s", tools)
	}
	if tools := toolsOf(removeRowFromTable(committed(), map[string]any{"name": "tr-1", "tool": "other"})); tools !=
		"count_users,echo_text,echo_text" {
		t.Errorf("a row no committed row equals removed %s", tools)
	}
	named := []any{map[string]any{"name": "tr-1", "tool": "echo_text"}}
	if len(removeRowFromTable(named, removed)) != 1 {
		t.Error("a named row was matched by its fields")
	}
	added := map[string]any{"name": "tr-10", "idx": float64(1), "tool": "count_users", "doctype": "Flow Agent Tool"}
	appended, _ := appendRow(committed(), added).([]any)
	if tools := toolsOf(appended); tools != "count_users,echo_text,echo_text" {
		t.Errorf("after adding count_users again: %s", tools)
	}
}

// toolsOf lists the tool of each row, comma-separated.
func toolsOf(rows []any) string {
	var out []string
	for _, r := range rows {
		row, _ := r.(map[string]any)
		out = append(out, getString(row, "tool"))
	}
	return strings.Join(out, ",")
}
