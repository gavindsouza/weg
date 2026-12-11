/*
Copyright © 2025 Gavin <me@gavv.in>

The diff a push plans: documents keyed by type and name on each side, so a
moved document is one update, not a delete and a create.
*/

package push

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/history"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// doc is one document, or one row of a rows type, as one side holds it.
type doc struct {
	et       site.EntityType
	name     string
	path     string
	data     map[string]any
	rowsFile string
}

// side is the documents of the touched files on one side of the diff, by
// identity, and the files that did not read as documents.
type side struct {
	docs    map[string]doc
	failed  map[string]bool
	invalid []string
}

// touched returns the JSON paths of the documents whose JSON or sibling
// files differ between base and local, sorted.
func touched(base, local map[string][]byte) []string {
	set := map[string]bool{}
	mark := func(p string) {
		if j, ok := export.EntityOfSibling(p); ok {
			p = j
		}
		if _, ok := history.EntityTypeOfPath(p); ok {
			set[p] = true
		}
	}
	for p, data := range local {
		if old, ok := base[p]; !ok || !bytes.Equal(old, data) {
			mark(p)
		}
	}
	for p := range base {
		if _, ok := local[p]; !ok {
			mark(p)
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// readSide assembles the documents at paths from files. local is HEAD's
// side, where a row without a name is a row to create; on the tip's side
// such a row names nothing to update or delete.
func readSide(files map[string][]byte, paths []string, local bool) side {
	s := side{docs: map[string]doc{}, failed: map[string]bool{}}
	read := export.FilesReader(files)
	for _, p := range paths {
		if _, ok := files[p]; !ok {
			continue
		}
		et, _ := history.EntityTypeOfPath(p)
		data, err := export.Assemble(et, p, read)
		if err != nil {
			s.fail(p, err.Error(), local)
			continue
		}
		def, _ := site.Lookup(et)
		if def.RowsKey != "" {
			s.addRows(def, p, data, local)
			continue
		}
		name, _ := data["name"].(string)
		if name == "" {
			s.fail(p, p+": it has no name", local)
			continue
		}
		s.docs[identity(et, name)] = doc{et: et, name: name, path: p, data: data}
	}
	return s
}

// fail records the file p as not a document, for why.
func (s *side) fail(p, why string, local bool) {
	s.failed[p] = true
	if !local {
		why = "on the site branch, " + why
	}
	s.invalid = append(s.invalid, why)
}

// addRows adds the rows of the per-DocType file p, each its own document.
// A row without a name is keyed by its file and place.
func (s *side) addRows(def site.EntityDef, p string, data map[string]any, local bool) {
	rows, _ := rowMaps(data[def.RowsKey])
	for i, row := range rows {
		name, _ := row["name"].(string)
		key := identity(def.Type, name)
		if name == "" {
			if !local {
				continue
			}
			key = fmt.Sprintf("%s\x00\x00%s#%d", def.Type, p, i)
		}
		s.docs[key] = doc{et: def.Type, name: name, path: p, data: row, rowsFile: p}
	}
}

// identity keys a document by its type and name.
func identity(et site.EntityType, name string) string {
	return string(et) + "\x00" + name
}

// pair matches the documents of the two sides by identity into changes:
// a document only at HEAD is a create, one only at the tip a delete, and
// one on both sides whose content differs an update. A file at HEAD that
// is not a document deletes nothing it held at the tip.
func pair(base, local side) []Change {
	var out []Change
	for k, l := range local.docs {
		b, ok := base.docs[k]
		switch {
		case !ok:
			out = append(out, newChange(Create, l, doc{}))
		case !equal(l.et, l.data, b.data):
			c := newChange(Update, l, b)
			if b.path != l.path {
				c.BasePath = b.path
			}
			out = append(out, c)
		}
	}
	for k, b := range base.docs {
		if _, ok := local.docs[k]; !ok && !local.failed[b.path] {
			out = append(out, newChange(Delete, b, b))
		}
	}
	slices.SortFunc(out, func(x, y Change) int {
		return cmp.Or(cmp.Compare(x.Path, y.Path), cmp.Compare(x.Name, y.Name), cmp.Compare(x.Action, y.Action))
	})
	return out
}

// newChange is the change a of the document at, whose tip copy is base.
func newChange(a Action, at, base doc) Change {
	def, _ := site.Lookup(at.et)
	c := Change{
		Type: at.et, Doctype: def.Doctype, Name: at.name, Path: at.path, Action: a, RowsFile: at.rowsFile,
	}
	if a != Delete {
		c.Local = at.data
	}
	if base.data != nil {
		c.Base = base.data
		c.Modified, _ = base.data["modified"].(string)
	}
	if a == Update && def.RowsKey == "" {
		c.RowDeletions = rowDeletions(def, base.data, at.data)
	}
	return c
}

// rowDeletions names the child table rows of base that local drops, as
// "<field> row <name>".
func rowDeletions(def site.EntityDef, base, local map[string]any) []string {
	var out []string
	for _, field := range slices.Sorted(maps.Keys(base)) {
		if baseRows, ok := rowMaps(base[field]); ok {
			localRows, _ := rowMaps(local[field])
			out = append(out, droppedRows(def, field, baseRows, localRows)...)
		}
	}
	return out
}

// droppedRows names the rows of the child table field that localRows
// drops from baseRows. A type that drops row metadata has no row names, so
// its rows are known by place: the rows past local's last are dropped,
// named by their 1-based place.
func droppedRows(def site.EntityDef, field string, baseRows, localRows []map[string]any) []string {
	var out []string
	if def.DropRowMeta {
		for i := len(localRows); i < len(baseRows); i++ {
			out = append(out, fmt.Sprintf("%s row %d", field, i+1))
		}
		return out
	}
	kept := map[string]bool{}
	for _, row := range localRows {
		if name, _ := row["name"].(string); name != "" {
			kept[name] = true
		}
	}
	for _, row := range baseRows {
		if name, _ := row["name"].(string); name != "" && !kept[name] {
			out = append(out, field+" row "+name)
		}
	}
	return out
}

// rowMaps returns the rows of a child table value, and whether v is one: a
// list whose every item is a row.
func rowMaps(v any) ([]map[string]any, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	rows := make([]map[string]any, 0, len(list))
	for _, item := range list {
		row, isRow := item.(map[string]any)
		if !isRow {
			return nil, false
		}
		rows = append(rows, row)
	}
	return rows, true
}

// equal reports whether two documents of type et hold the same content.
func equal(et site.EntityType, a, b map[string]any) bool {
	na, errA := json.Marshal(normalize(et, a))
	nb, errB := json.Marshal(normalize(et, b))
	return errA == nil && errB == nil && bytes.Equal(na, nb)
}

// normalize returns doc without what a comparison ignores: the modified
// and modified_by the site rewrites on every save, at the top and in
// every child table row, and the code fields that are empty, since an
// empty one has no sibling file and so reads back absent.
func normalize(et site.EntityType, doc map[string]any) map[string]any {
	out := make(map[string]any, len(doc))
	for k, v := range doc {
		if k == "modified" || k == "modified_by" {
			continue
		}
		if rows, ok := rowMaps(v); ok {
			v = normalizeRows(rows)
		}
		out[k] = v
	}
	def, _ := site.Lookup(et)
	for _, cf := range def.CodeFields {
		if v, ok := out[cf.Field]; ok && (v == nil || v == "") {
			delete(out, cf.Field)
		}
	}
	return out
}

// normalizeRows returns copies of rows without modified and modified_by.
func normalizeRows(rows []map[string]any) []any {
	out := make([]any, len(rows))
	for i, row := range rows {
		clean := maps.Clone(row)
		delete(clean, "modified")
		delete(clean, "modified_by")
		out[i] = clean
	}
	return out
}
