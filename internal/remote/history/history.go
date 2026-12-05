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

// DoctypeToEntityType maps Frappe doctype names to our entity types
var DoctypeToEntityType = map[string]site.EntityType{
	"DocType":         site.EntityDocType,
	"Custom Field":    site.EntityCustomField,
	"Property Setter": site.EntityPropertySetter,
	"Client Script":   site.EntityClientScript,
	"Server Script":   site.EntityServerScript,
	"Report":          site.EntityReport,
	"Print Format":    site.EntityPrintFormat,
	"Workflow":        site.EntityWorkflow,
	"Notification":    site.EntityNotification,
	"Letter Head":     site.EntityLetterHead,
}

// VersionedDoctypes returns the list of doctypes we track versions for
func VersionedDoctypes() []string {
	return []string{
		"DocType",
		"Custom Field",
		"Property Setter",
		"Client Script",
		"Server Script",
		"Report",
		"Print Format",
		"Workflow",
		"Notification",
		"Letter Head",
	}
}

// enabledVersionedDoctypes filters VersionedDoctypes down to the entity types
// enabled in the site config, so disabled entities (e.g. notifications, off by
// default) are neither fetched nor replayed into history.
func (f *Fetcher) enabledVersionedDoctypes() []string {
	var result []string
	for _, dt := range VersionedDoctypes() {
		if f.Config.Sync.Entities.Enabled(DoctypeToEntityType[dt]) {
			result = append(result, dt)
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
