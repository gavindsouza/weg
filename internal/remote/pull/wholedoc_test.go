/*
Copyright © 2025 Gavin <me@gavv.in>

The whole-document assertion: every replayed commit holds each document it
writes as a whole, never only the fields a Version changed.
*/
package pull

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/history"
	remote "github.com/gavindsouza/weg/internal/remote/site"
)

// requireWholeDocuments fails the test unless every commit reachable from
// HEAD in the repository at dir holds whole documents: each entity file a
// commit adds or modifies has the key set of that document's final state in
// final (export path -> document: the site's current copy, or the Deleted
// Document data of one deleted since), less the code fields its sibling
// files hold. In a Custom Field or Property Setter file, each row has the
// key set of its final row, matched by name. An entity file final does not
// name fails the test too.
func requireWholeDocuments(t *testing.T, dir string, final map[string]map[string]any) {
	t.Helper()
	for _, c := range strings.Fields(gitRun(t, dir, "rev-list", "--reverse", "HEAD")) {
		out := gitRun(t, dir, "diff-tree", "--no-commit-id", "-r", "-m", "--root", "--name-status", c)
		for _, line := range strings.Split(out, "\n") {
			status, path, ok := strings.Cut(line, "\t")
			if !ok || (status != "A" && status != "M") {
				continue
			}
			et, isEntity := history.EntityTypeOfPath(path)
			if !isEntity {
				continue
			}
			want, known := final[path]
			if !known {
				t.Errorf("commit %.7s writes %s, which no final document names", c, path)
				continue
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(gitRun(t, dir, "show", c+":"+path)), &got); err != nil {
				t.Errorf("commit %.7s: %s is not a JSON object: %v", c, path, err)
				continue
			}
			requireSameKeys(t, c, path, got, withoutCode(et, want))
			if def, _ := remote.Lookup(et); def.RowsKey != "" {
				requireWholeRows(t, c, path, got[def.RowsKey], want[def.RowsKey])
			}
		}
	}
}

// withoutCode returns doc without the code fields of et: they are kept in
// sibling files, not in the JSON.
func withoutCode(et remote.EntityType, doc map[string]any) map[string]any {
	def, _ := remote.Lookup(et)
	out := maps.Clone(doc)
	for _, cf := range def.CodeFields {
		delete(out, cf.Field)
	}
	return out
}

// requireWholeRows checks each row of a per-DocType file against its final
// row of the same name.
func requireWholeRows(t *testing.T, c, path string, got, want any) {
	t.Helper()
	finalRows := map[string]map[string]any{}
	for _, row := range anyMaps(want) {
		name, _ := row["name"].(string)
		finalRows[name] = row
	}
	for _, row := range anyMaps(got) {
		name, _ := row["name"].(string)
		wantRow, ok := finalRows[name]
		if !ok {
			t.Errorf("commit %.7s: %s holds row %q, which no final document names", c, path, name)
			continue
		}
		requireSameKeys(t, c, path+" row "+name, row, wantRow)
	}
}

// requireSameKeys fails the test when got and want have different key sets.
func requireSameKeys(t *testing.T, c, what string, got, want map[string]any) {
	t.Helper()
	gotKeys, wantKeys := slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want))
	if !slices.Equal(gotKeys, wantKeys) {
		t.Errorf("commit %.7s: %s holds keys %v, want the whole document's %v", c, what, gotKeys, wantKeys)
	}
}

// anyMaps returns the object rows of a decoded JSON list (or of a
// []map[string]any built by a test).
func anyMaps(v any) []map[string]any {
	if rows, ok := v.([]map[string]any); ok {
		return rows
	}
	list, _ := v.([]any)
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if row, ok := item.(map[string]any); ok {
			out = append(out, row)
		}
	}
	return out
}
