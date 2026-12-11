/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package history

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/site"
)

// deletionOf is a Deleted Document row of doc, deleted at creation by
// owner, carrying doc as its data.
func deletionOf(t *testing.T, name, owner, creation string, doc map[string]any) site.VersionRecord {
	t.Helper()
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return site.VersionRecord{
		Name: name, RefDoctype: getString(doc, "doctype"), Docname: getString(doc, "name"),
		Owner: owner, Creation: creation, Data: string(data), Deleted: true,
	}
}

// streamCommits runs StreamHistory on a clone (nothing committed) with the
// given deletions and returns its commits and result.
func streamCommits(
	t *testing.T, f *Fetcher, tmpDir string, deletions []site.VersionRecord,
) ([]ReconstructedCommit, *HistoryResult) {
	t.Helper()
	var commits []ReconstructedCommit
	res, err := f.StreamHistory(t.Context(), tmpDir, map[string]bool{}, nil, nil,
		HistoryOptions{Baseline: map[string][]byte{}, Deletions: deletions},
		func(c ReconstructedCommit) error {
			commits = append(commits, c)
			return nil
		})
	if err != nil {
		t.Fatalf("StreamHistory: %v", err)
	}
	return commits, res
}

// A Custom Field row deleted inside the window, the last of its DocType,
// is replayed from its Deleted Document data in its DocType's file, filed
// under that DocType's module: a create holding the whole row, its edit
// and its deletion.
func TestStreamHistory_DeletedRowFromItsData(t *testing.T) {
	f := newTestFetcher(t)
	f.docTypeModules = map[string]string{"Note": "Custom"}
	tmpDir := t.TempDir()
	row := map[string]any{
		"doctype": "Custom Field", "name": "Note-x", "dt": "Note", "fieldname": "x", "label": "X",
		"hidden": 1, "is_system_generated": 0, "owner": "a@example.com", "creation": "2024-01-01 00:00:00",
	}
	writeVersionJSONL(t, tmpDir, "Custom Field", site.VersionRecord{
		Name: "v1", RefDoctype: "Custom Field", Docname: "Note-x", Owner: "b@example.com",
		Creation: "2024-01-02 00:00:00", Data: `{"changed":[["hidden",0,1]]}`,
	})
	commits, res := streamCommits(t, f, tmpDir, []site.VersionRecord{
		deletionOf(t, "DEL-1", "c@example.com", "2024-01-03 00:00:00", row),
	})

	if len(commits) != 3 || len(res.Unplaced) != 0 {
		t.Fatalf("commits = %+v, unplaced %v; want create, edit and deletion", commits, res.Unplaced)
	}
	const path = "custom/custom_field/note.json"
	for i, c := range commits[:2] {
		rows := rowList(c.Content["custom_fields"])
		if c.FilePath != path || len(rows) != 1 ||
			!slices.Equal(slices.Sorted(maps.Keys(rows[0])), slices.Sorted(maps.Keys(row))) {
			t.Errorf("commit %d writes %s: %v, want the whole row", i, c.FilePath, c.Content)
		}
	}
	if got := rowList(commits[0].Content["custom_fields"])[0]["hidden"]; got != float64(0) {
		t.Errorf("created row's hidden = %v, want 0 (the edit undone)", got)
	}
	if got := commits[2].Removed; len(got) != 1 || got[0] != path {
		t.Errorf("deletion removes %v, want %s", got, path)
	}
}

// A deleted document whose module cannot be told is filed under the
// catch-all module and named, and a Deleted Document row whose data is not
// JSON is dropped and named: the document it deleted, exported by no one
// now, is not replayed.
func TestStreamHistory_DeletedDataUnplacedOrUnreadable(t *testing.T) {
	f := newTestFetcher(t)
	f.docTypeModules = map[string]string{"Lost": "_"}
	tmpDir := t.TempDir()
	lost := map[string]any{
		"doctype": "Client Script", "name": "Orphan", "dt": "Lost", "script": "x()",
		"owner": "a@example.com", "creation": "2024-01-01 00:00:00",
	}
	writeVersionJSONL(t, tmpDir, "Client Script", site.VersionRecord{
		Name: "v1", RefDoctype: "Client Script", Docname: "Broken", Owner: "b@example.com",
		Creation: "2024-01-02 00:00:00", Data: `{"changed":[["script","a()","b()"]]}`,
	})
	bad := site.VersionRecord{
		Name: "DEL-bad", RefDoctype: "Client Script", Docname: "Broken", Owner: "c@example.com",
		Creation: "2024-01-03 00:00:00", Data: `{"name":`, Deleted: true,
	}
	commits, res := streamCommits(t, f, tmpDir, []site.VersionRecord{
		deletionOf(t, "DEL-1", "c@example.com", "2024-01-03 00:00:00", lost), bad,
	})

	if len(res.Unplaced) != 1 || res.Unplaced[0] != "Client Script Orphan" {
		t.Errorf("Unplaced = %v, want Client Script Orphan", res.Unplaced)
	}
	if len(commits) != 2 || commits[0].FilePath != "_/client_script/orphan.json" {
		t.Errorf("commits = %+v, want Orphan's create and deletion under _/", commits)
	}
	if len(res.Dropped) != 1 || !strings.Contains(res.Dropped[0], "DEL-bad") {
		t.Errorf("Dropped = %v, want DEL-bad named", res.Dropped)
	}
	if res.Unexported != 1 || res.DeletionsUnexported != 1 {
		t.Errorf("unexported = %d versions, %d deletions; want Broken's 1 and 1",
			res.Unexported, res.DeletionsUnexported)
	}
}
