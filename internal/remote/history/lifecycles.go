/*
Copyright © 2025 Gavin <me@gavv.in>

Document lifecycles: where a replay starts each document (or Custom Field /
Property Setter row) from. A unit's deletions in the window split its records
into lifecycles; each starts from its end state (the document as it is now,
or as a Deleted Document row's data holds it) with the lifecycle's replayed
changes undone, so every replayed commit holds a whole document (ADR 0012,
decision 7).
*/

package history

import (
	"encoding/json"
	"fmt"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// deletedDoc is one deletion of a unit in the window: the Deleted Document
// row, and the document it holds when the row carries readable data in the
// export's scope, with where that document was filed.
type deletedDoc struct {
	rec    site.VersionRecord
	data   map[string]any // nil when unknown
	path   string         // the document's export path; "" for a row
	module string
}

// placement is where an export file lives and under which module.
type placement struct{ path, module string }

// addDeletions indexes the window's deletions, oldest first, per unit. A
// deletion's data, when the row carries it, is the end state of the
// lifecycle the deletion ends; place files it under its module as the fetch
// would. Data that is not JSON is named in dropped, and data outside the
// export's filter (a standard Report, a system generated Custom Field) or
// filed outside [scope] modules is left unknown.
func (h *historyIndex) addDeletions(
	deletions []site.VersionRecord, place func(site.EntityDef, map[string]any) string,
) {
	for _, d := range deletions {
		def, ok := shippedDoctype(d.RefDoctype)
		if !ok {
			continue
		}
		unit := entityKey(def.Type, d.Docname)
		del := deletedDoc{rec: d}
		if data, ok := h.deletedData(d); ok && exportable(def, data) {
			del.data = data
			h.place(def, &del, place)
		}
		h.deletions[unit] = append(h.deletions[unit], del)
	}
}

// deletedData parses a deletion's data. It reports false when the row
// carries none, and names data that is not a JSON object in dropped.
func (h *historyIndex) deletedData(d site.VersionRecord) (map[string]any, bool) {
	if d.Data == "" {
		return nil, false
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(d.Data), &data); err != nil || data == nil {
		h.dropped = append(h.dropped,
			fmt.Sprintf("deleted document %s (%s/%s): bad data JSON: %v", d.Name, d.RefDoctype, d.Docname, err))
		return nil, false
	}
	return data, true
}

// exportable reports whether a document matches its type's list filter, so
// the export would have held it.
func exportable(def site.EntityDef, doc map[string]any) bool {
	for field, want := range def.ListFilters {
		if fmt.Sprint(doc[field]) != fmt.Sprint(want) {
			return false
		}
	}
	return true
}

// place files a deleted document under the module place gives it, or a
// deleted row in its target DocType's file. A document place cannot file
// lands under the catch-all module and is named in unplaced. One filed
// outside [scope] modules keeps no data.
func (h *historyIndex) place(
	def site.EntityDef, del *deletedDoc, place func(site.EntityDef, map[string]any) string,
) {
	if def.RowsKey == "" {
		module := place(def, del.data)
		if !h.scope.has(module) {
			del.data = nil
			return
		}
		del.module = module
		del.path = export.FilePath(def.Type, del.rec.Docname, del.module)
		if del.module == "_" {
			h.unplaced = append(h.unplaced, fmt.Sprintf("%s %s", def.Doctype, del.rec.Docname))
		}
		return
	}
	target := getString(del.data, def.RowTarget)
	if target == "" {
		del.data = nil
		return
	}
	unit, file := entityKey(def.Type, del.rec.Docname), entityKey(def.Type, target)
	_, cur := h.current[file]
	_, base := h.basePath[file]
	_, known := h.placed[file]
	if !cur && !base && !known {
		module := place(def, del.data)
		if !h.scope.has(module) {
			del.data = nil
			return
		}
		h.placed[file] = placement{path: export.FilePath(def.Type, target, module), module: module}
		if module == "_" {
			h.unplaced = append(h.unplaced, fmt.Sprintf("%s %s", def.Doctype, del.rec.Docname))
		}
	}
	if _, ok := h.rowFile[unit]; !ok {
		h.rowFile[unit] = file
	}
}

// deletedWithData reports whether a deletion's data describes the unit.
func (h *historyIndex) deletedWithData(unit string) bool {
	for _, d := range h.deletions[unit] {
		if d.data != nil {
			return true
		}
	}
	return false
}

// deletion returns the deletion that ends ref's lifecycle, if one does.
func (h *historyIndex) deletion(ref unitRef) (deletedDoc, bool) {
	dels := h.deletions[ref.unit]
	if ref.seg < len(dels) {
		return dels[ref.seg], true
	}
	return deletedDoc{}, false
}

// end is the state ref's lifecycle ends in: the data of the deletion that
// ends it, else the document (or row) as it is now. It reports false when
// that is unknown.
func (h *historyIndex) end(ref unitRef) (map[string]any, bool) {
	if d, ok := h.deletion(ref); ok {
		return d.data, d.data != nil
	}
	if def, _ := site.Lookup(ref.et); def.RowsKey != "" {
		row, ok := h.currentRows[ref.unit]
		return row, ok
	}
	cur, ok := h.current[ref.file]
	return cur.Data, ok
}

// startsCommitted reports whether ref's lifecycle starts from the committed
// export: the first one of a document (or row) the baseline holds.
func (h *historyIndex) startsCommitted(ref unitRef) bool {
	if ref.seg > 0 {
		return false
	}
	if def, _ := site.Lookup(ref.et); def.RowsKey != "" {
		return h.baseRows[ref.unit]
	}
	_, base := h.basePath[ref.unit]
	return base
}

// deletedCreations synthesizes a creation record, by its owner at its
// creation, for each lifecycle a deletion's data describes that began
// inside the window: after the window's start and after the unit's
// deletion before it.
func (h *historyIndex) deletedCreations(window HistoryWindow) []site.VersionRecord {
	var recs []site.VersionRecord
	for _, dels := range h.deletions {
		for n, d := range dels {
			if d.data != nil && bornInWindow(window, d.data, dels[:n]) {
				recs = append(recs, site.VersionRecord{
					RefDoctype: d.rec.RefDoctype, Docname: d.rec.Docname, Owner: getString(d.data, "owner"),
					Creation: getString(d.data, "creation"), Synthetic: true,
				})
			}
		}
	}
	return recs
}

// bornInWindow reports whether doc was created after the window's start
// and after the last of the unit's earlier deletions.
func bornInWindow(window HistoryWindow, doc map[string]any, earlier []deletedDoc) bool {
	t, ok := window.ParseSiteTime(getString(doc, "creation"))
	if !ok || (!window.Since.IsZero() && !t.After(window.Since)) {
		return false
	}
	if len(earlier) == 0 {
		return true
	}
	prev, ok := window.ParseSiteTime(earlier[len(earlier)-1].rec.Creation)
	return !ok || t.After(prev)
}
