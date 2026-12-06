/*
Copyright © 2025 Gavin <me@gavv.in>

Removals: the site's Deleted Document rows, replayed as deletion commits, and
the committed export files (or Custom Field / Property Setter rows) the
current fetch no longer produces, removed only when the site confirms it.
*/

package history

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"

	"github.com/gavindsouza/weg/internal/remote/site"
)

// deletedDocumentFields are the Deleted Document columns a replay needs:
// what was deleted, by whom and when.
var deletedDocumentFields = []string{"name", "deleted_doctype", "deleted_name", "owner", "creation"}

// deletionFields are the Deleted Document columns read, with the deleted
// document itself when withData.
func deletionFields(withData bool) []string {
	if withData {
		return append(slices.Clone(deletedDocumentFields), "data")
	}
	return deletedDocumentFields
}

// buildDeletionFilters builds the Frappe filter list for the Deleted Document
// rows of doctypes inside window. Deleted Document.creation is naive site
// time, like Version.creation, so the bounds are converted the same way.
func buildDeletionFilters(doctypes []string, window HistoryWindow) []any {
	filters := []any{[]any{"Deleted Document", "deleted_doctype", "in", doctypes}}
	loc := window.location()
	if !window.Since.IsZero() {
		filters = append(filters, []any{"Deleted Document", "creation", ">", window.Since.In(loc).Format(frappeFilterLayout)})
	}
	if !window.Until.IsZero() {
		filters = append(filters,
			[]any{"Deleted Document", "creation", "<=", window.Until.In(loc).Format(frappeFilterLayout)})
	}
	return filters
}

// FetchDeletions returns the site's Deleted Document rows for the enabled
// entity doctypes created inside window, oldest first, as records with
// Deleted set: Docname is the deleted document, Owner the user who deleted
// it and Creation when. With withData, Data holds the deleted document as
// the row stores it, which a replay starts that document from. Frappe
// writes no Version on delete, so these rows are the only record of who
// removed a document. Pages are read in creation order from a keyset, as
// the Versions are.
func (f *Fetcher) FetchDeletions(
	ctx context.Context, window HistoryWindow, withData bool,
) ([]site.VersionRecord, error) {
	f.checkPresence(ctx)
	doctypes := f.enabledVersionedDoctypes()
	if len(doctypes) == 0 {
		return nil, nil
	}
	base := buildDeletionFilters(doctypes, window)
	fields := deletionFields(withData)

	var recs []site.VersionRecord
	var cur keyset
	for {
		filters, skip := cur.page("Deleted Document", base)
		body, err := f.Client.GetListPage(ctx, "Deleted Document", site.ListQuery{
			Filters: filters,
			Fields:  fields,
			OrderBy: "creation asc, name asc",
			Start:   skip,
			Length:  versionPageSize,
		})
		if err != nil {
			return nil, err
		}
		page, err := deletionPage(body, withData)
		if err != nil {
			return nil, err
		}
		fresh := 0
		for _, d := range page {
			if cur.take(d.Name, d.Creation) {
				fresh++
				recs = append(recs, d)
			}
		}
		if len(page) < versionPageSize {
			break
		}
		if fresh == 0 {
			return nil, fmt.Errorf("deleted documents: %w", errNoProgress)
		}
	}
	sort.SliceStable(recs, func(i, j int) bool { return lessVersion(recs[i], recs[j]) })
	return recs, nil
}

// deletionPage decodes a page of Deleted Document rows as deletion records,
// with their data when withData.
func deletionPage(body []byte, withData bool) ([]site.VersionRecord, error) {
	var page struct {
		Data []struct {
			Name           string `json:"name"`
			DeletedDoctype string `json:"deleted_doctype"`
			DeletedName    string `json:"deleted_name"`
			Owner          string `json:"owner"`
			Creation       string `json:"creation"`
			Data           string `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("parse deleted documents: %w", err)
	}
	recs := make([]site.VersionRecord, 0, len(page.Data))
	for _, d := range page.Data {
		rec := site.VersionRecord{
			Name:       d.Name,
			RefDoctype: d.DeletedDoctype,
			Docname:    d.DeletedName,
			Owner:      d.Owner,
			Creation:   d.Creation,
			Deleted:    true,
		}
		if withData {
			rec.Data = d.Data
		}
		recs = append(recs, rec)
	}
	return recs, nil
}
