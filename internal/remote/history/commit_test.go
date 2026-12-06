package history

import "testing"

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
