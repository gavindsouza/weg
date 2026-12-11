/*
Copyright © 2025 Gavin <me@gavv.in>

The body a push sends for a document: the export's copy, reassembled from
its JSON and sibling files, without what the site sets itself or what an
export never holds.
*/

package push

import (
	"maps"
	"slices"
	"strings"

	"github.com/gavindsouza/weg/internal/remote/site"
)

// siteSet are the fields the site sets on every save, which a push never
// sends: an update's modified goes with UpdateDoc, as the value it was
// based on.
var siteSet = []string{"modified", "modified_by", "creation", "owner"}

// outgoing returns the body a push sends for the change c of a document of
// type def, whose copy on the site is siteDoc (nil when the site has none).
// It is c's Local without the fields the site sets, the keys starting
// "__", def's DropFields and the Password fields in secrets, at the top and
// in child table rows: a field an export never holds is never sent. A type
// that drops row metadata gets each row's name back from the site's row at
// the same place in the same table, so Frappe updates those rows; Frappe
// replaces the table, so a row past the site's last is created and the
// site's rows past the local last are removed. A code field Local lacks
// whose Base held text is sent empty: its sibling file was deleted. For a
// type exported as rows, the body is the row itself.
func outgoing(def site.EntityDef, c Change, siteDoc map[string]any, secrets site.Secrets) map[string]any {
	body := maps.Clone(c.Local)
	if body == nil {
		body = map[string]any{}
	}
	for _, f := range slices.Concat(siteSet, def.DropFields) {
		delete(body, f)
	}
	for field, v := range body {
		if neverSent(def, field, secrets) {
			delete(body, field)
			continue
		}
		if rows, ok := rowMaps(v); ok && def.RowsKey == "" {
			siteRows, _ := rowMaps(siteDoc[field])
			body[field] = outgoingRows(def, field, rows, siteRows, secrets)
		}
	}
	for _, cf := range def.CodeFields {
		if _, held := body[cf.Field]; !held {
			if was, _ := c.Base[cf.Field].(string); was != "" {
				body[cf.Field] = ""
			}
		}
	}
	return body
}

// neverSent reports whether a document's own field is left out of a body:
// a key starting "__", or a Password field in secrets, named as a field of
// the rows under the rows key for a type exported as rows.
func neverSent(def site.EntityDef, field string, secrets site.Secrets) bool {
	if def.RowsKey != "" {
		return strings.HasPrefix(field, "__") || secrets[def.RowsKey+"."+field]
	}
	return strings.HasPrefix(field, "__") || secrets[field]
}

// outgoingRows returns copies of the rows of the child table field without
// their Password fields in secrets, each named after the site's row at its
// place when def drops row metadata.
func outgoingRows(def site.EntityDef, field string, rows, siteRows []map[string]any, secrets site.Secrets) []any {
	out := make([]any, len(rows))
	for i, row := range rows {
		row = maps.Clone(row)
		for f := range row {
			if secrets[field+"."+f] {
				delete(row, f)
			}
		}
		if def.DropRowMeta {
			delete(row, "name")
			if i < len(siteRows) {
				if name, _ := siteRows[i]["name"].(string); name != "" {
					row["name"] = name
				}
			}
		}
		out[i] = row
	}
	return out
}
