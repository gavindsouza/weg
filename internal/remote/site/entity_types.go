/*
Copyright © 2025 Gavin <me@gavv.in>

Core entity types for syncing customizations from remote Frappe sites.
*/

package site

// Entity represents a fetched entity with metadata
type Entity struct {
	Type     EntityType
	Name     string
	Module   string
	Data     map[string]any
	FilePath string // Relative path where this should be saved
}

// FetchResult contains the results of fetching all entities
type FetchResult struct {
	Entities  []Entity
	Modules   map[string]ModuleInfo
	FrappeVer string
	Apps      map[string]AppInfo

	// Incomplete names, per entity type, the documents that were listed
	// but could not be read (with the error), so they are missing from
	// Entities although the site has them.
	Incomplete map[EntityType][]string

	// ModuleLookupFailed names the DocTypes whose module could not be read
	// (with the error): what belongs to them was placed under the catch-all
	// module "_" instead of its own, so file paths are not where they would be.
	ModuleLookupFailed []string

	// DeletedDuringFetch names the documents ("<DocType> <name>") the fetch
	// listed that then answered 404 while their DocType still lists: they
	// were deleted while the fetch ran, so they are not in Entities and do
	// not make the fetch incomplete.
	DeletedDuringFetch []string

	// Secrets are, per entity type fetched, its Password fields: what the
	// export of its documents leaves out.
	Secrets map[EntityType]Secrets
}
