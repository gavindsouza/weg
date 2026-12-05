/*
Copyright © 2025 Gavin <me@gavv.in>

Core entity types for syncing customizations from remote Frappe sites.
*/

package site

// EntityType represents a type of syncable entity
type EntityType string

const (
	EntityDocType        EntityType = "doctype"
	EntityCustomField    EntityType = "custom_field"
	EntityPropertySetter EntityType = "property_setter"
	EntityClientScript   EntityType = "client_script"
	EntityServerScript   EntityType = "server_script"
	EntityReport         EntityType = "report"
	EntityPrintFormat    EntityType = "print_format"
	EntityWorkflow       EntityType = "workflow"
	EntityNotification   EntityType = "notification"
	EntityWorkspace      EntityType = "workspace"
	EntityLetterHead     EntityType = "letter_head"
	EntityWebTemplate    EntityType = "web_template"
	EntityNumberCard     EntityType = "number_card"
	EntityDashboard      EntityType = "dashboard"
	EntityDashboardChart EntityType = "dashboard_chart"
)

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
}

// Enabled reports whether an entity type is synced.
func (e EntitySyncSettings) Enabled(et EntityType) bool {
	return map[EntityType]bool{
		EntityDocType:        e.DocType,
		EntityCustomField:    e.CustomField,
		EntityPropertySetter: e.PropertySetter,
		EntityClientScript:   e.ClientScript,
		EntityServerScript:   e.ServerScript,
		EntityReport:         e.Report,
		EntityPrintFormat:    e.PrintFormat,
		EntityWorkflow:       e.Workflow,
		EntityNotification:   e.Notification,
		EntityLetterHead:     e.LetterHead,
		EntityWorkspace:      e.Workspace,
		EntityWebTemplate:    e.WebTemplate,
		EntityNumberCard:     e.NumberCard,
		EntityDashboard:      e.Dashboard,
		EntityDashboardChart: e.DashboardChart,
	}[et]
}
