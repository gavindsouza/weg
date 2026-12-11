/*
Copyright © 2025 Gavin <me@gavv.in>

History fetching for tracking entity version history from Frappe sites.
*/

// Package history fetches a site's exported records and their Version
// history, and plans and replays that history as commits of the export.
package history

import "github.com/gavindsouza/weg/internal/remote/site"

// HistoryEntry represents a single change in the version history
type HistoryEntry struct {
	Timestamp   string // Creation timestamp from Version
	Author      string // Who made the change (owner field)
	DocType     string // The doctype that was changed
	DocName     string // The document name
	Action      string // "create", "update", "delete"
	VersionData string // Raw version data JSON for generating commit messages
	VersionName string // Name of the Version document (for traceability)
	EntityType  site.EntityType
	Module      string
	FilePath    string
	EntityData  map[string]any // Current entity data for metadata extraction
}

// shippedDoctype returns the registry row of the shipped entity type whose
// Versions carry doctype.
func shippedDoctype(doctype string) (site.EntityDef, bool) {
	def, ok := site.ByDoctype(doctype)
	return def, ok && def.Shipped
}

// shippedType returns the registry row of et when weg exports it.
func shippedType(et site.EntityType) (site.EntityDef, bool) {
	def, ok := site.Lookup(et)
	return def, ok && def.Shipped
}

// VersionedDoctypes returns the doctypes whose Versions are replayed: every
// shipped entity type's, in registry order.
func VersionedDoctypes() []string {
	var result []string
	for _, def := range site.Entities() {
		if def.Shipped {
			result = append(result, def.Doctype)
		}
	}
	return result
}

// enabledVersionedDoctypes filters VersionedDoctypes down to the entity types
// enabled in the site config, so disabled entities (e.g. notifications, off by
// default) are neither fetched nor replayed into history, and to those the
// site has (checkPresence).
func (f *Fetcher) enabledVersionedDoctypes() []string {
	var result []string
	for _, def := range site.Entities() {
		if def.Shipped && site.Enabled(f.Config, def.Type) && f.present(def) {
			result = append(result, def.Doctype)
		}
	}
	return result
}

// getString extracts a string value from a map
func getString(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}
