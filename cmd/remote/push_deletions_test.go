/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package remote

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// A file that moved to another path still holds its document, so push
// does not delete that document on the site; a file whose document is gone
// from the export is still a deletion.
func TestFindDeletedEntitiesSkipsMovedDocuments(t *testing.T) {
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q")
	write := func(p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
	}
	write("custom/workflow/flow.json", `{"name": "Flow"}`)
	write("custom/server_script/gone.json", `{"name": "Gone"}`)
	write("custom/custom_field/lead.json", `{"doctype": "Lead", "custom_fields": []}`)
	write("custom/client_script/local.json", `{"name": "Local"}`)
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	os.MkdirAll(filepath.Join(dir, ".weg"), 0o755)
	os.WriteFile(filepath.Join(dir, ".weg", "last_push_commit"), []byte(gitRun(t, dir, "rev-parse", "HEAD")), 0o644)
	gitRun(t, dir, "rm", "-q", "custom/workflow/flow.json", "custom/server_script/gone.json", "custom/custom_field/lead.json")
	write("workplace/workflow/flow.json", `{"name": "Flow"}`)
	write("workplace/custom_field/lead.json", `{"doctype": "Lead", "custom_fields": []}`)
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "chore(sync): reconcile")
	// Deleted in the working tree only: HEAD still has it.
	os.Remove(filepath.Join(dir, "custom", "client_script", "local.json"))

	got, err := findDeletedEntities(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].name != "Gone" {
		t.Fatalf("deleted = %+v, want only Gone", got)
	}
	got, err = findDeletedEntities(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range got {
		names = append(names, e.name)
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "Gone,Local" {
		t.Fatalf("deleted with uncommitted = %v, want Gone,Local", names)
	}
}
