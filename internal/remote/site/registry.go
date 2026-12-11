/*
Copyright © 2025 Gavin <me@gavv.in>

The entity registry: the one table that declares every doctype weg exports,
where its files go and how its history is described.
*/

package site

import (
	"github.com/gavindsouza/weg/internal/files/sitetoml"
	"github.com/gavindsouza/weg/internal/frappe/compat"
)

// EntityType names an entity type by its key in the [sync.entities] table
// of site.toml, which is also its folder in an export.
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
	EntityFlowAgent      EntityType = "flow_agent"
	EntityFlowTool       EntityType = "flow_tool"
	EntityFlowTrigger    EntityType = "flow_trigger"
	EntityFlowSkill      EntityType = "flow_skill"
)

// CommitStyle picks how a replayed commit of an entity type is described.
type CommitStyle int

// The commit styles. StyleGeneric describes a change by its fields.
const (
	StyleGeneric CommitStyle = iota
	StyleServerScript
	StyleClientScript
	StyleReport
	StyleDocType
	StyleWorkflow
	StyleCustomField
	StylePropertySetter
	StyleNotification
)

// Presence says how weg learns whether a site has an entity type's doctype.
type Presence int

const (
	// PresenceAlways is a doctype every supported Frappe version has.
	PresenceAlways Presence = iota
	// PresenceDocTypeListed is a doctype only some sites have; one DocType
	// list call decides it.
	PresenceDocTypeListed
)

// CodeField is a field written as a sibling file of the document's JSON,
// named <name><Suffix>.
type CodeField struct{ Field, Suffix string }

// EntityDef declares one entity type.
type EntityDef struct {
	Type    EntityType
	Doctype string // the Frappe doctype, as Versions name it
	Label   string // plural, for people
	Shipped bool   // fetched, exported and replayed; false declares a type weg does not export yet

	// ListFilters is the fetch's list filter. A site's copy of a document
	// is exportable when it matches it.
	ListFilters map[string]any
	// Place reads a document's own module, or refDoctype, the DocType whose
	// module it is filed under. Nil for a type with no export layout.
	Place func(doc map[string]any) (module, refDoctype string)
	// PlaceFields are the fields Place reads; the fetch lists them with name.
	PlaceFields []string
	// FolderPerDoc files a document at <module>/<type>/<name>/<name>.json
	// instead of <module>/<type>/<name>.json.
	FolderPerDoc bool
	// RowsKey and RowTarget mark a type exported as rows of one file per
	// DocType: the rows under RowsKey, grouped by the DocType in RowTarget.
	RowsKey, RowTarget string

	CodeFields []CodeField
	// DropFields are the document's own fields its export never holds.
	DropFields []string
	// DropRowMeta leaves RowMeta out of every child table row.
	DropRowMeta bool

	RowNoun   string // one child table row in commit messages; "" means "row"
	Style     CommitStyle
	MinFrappe string // the first Frappe version with the doctype; "" for every supported version
	Presence  Presence

	// Setting is the type's switch in [sync.entities].
	Setting func(*sitetoml.Entities) *bool

	// PushStage orders a push: creates and updates run in ascending stage,
	// deletions in descending stage, so a document is written after the
	// ones it links to and deleted before them.
	PushStage int
	// CheckLinks makes a push name a missing link target before anything
	// is written.
	CheckLinks bool
}

// RowMeta are the fields Frappe sets on every child table row; a type with
// DropRowMeta does not export them. A row keeps its link field and order.
var RowMeta = []string{"name", "parent", "parenttype", "parentfield", "owner", "creation", "modified"}

// flowMinimum is the first Frappe version with the Flow doctypes.
var flowMinimum = mustFeatureMinimum("flow")

func mustFeatureMinimum(name string) string {
	v, err := compat.FeatureMinimum(name)
	if err != nil {
		panic(err)
	}
	return v
}

// flowRow declares a Flow doctype (ADR 0013). Flow records have no module,
// so they are filed under the fixed module Flow, and only the site's own
// records are exported: the rows an app ships are system generated. A site
// lists the type in its DocTypes only from Flow's first release. A push
// writes Flow records in stage order, Skills and Tools before the Agents
// that use them and Agents before their Triggers, and checks their links
// first.
func flowRow(
	et EntityType, doctype, label string, stage int, code []CodeField, drop []string,
	setting func(*sitetoml.Entities) *bool,
) EntityDef {
	return EntityDef{
		Type: et, Doctype: doctype, Label: label, Shipped: true,
		ListFilters: map[string]any{"is_system_generated": 0}, Place: fixedModule("Flow"),
		CodeFields: code, DropFields: drop, DropRowMeta: true,
		MinFrappe: flowMinimum, Presence: PresenceDocTypeListed, Setting: setting,
		PushStage: stage, CheckLinks: true,
	}
}

// The push stages. A DocType goes first, since every other type may
// reference it; the Flow stages follow ADR 0013.
const (
	stageDocType = 0
	stageDefault = 1
	stageAgent   = 2
	stageTrigger = 3
)

// ownModule files a document under its own module.
func ownModule(doc map[string]any) (module, refDoctype string) { return str(doc, "module"), "" }

// moduleOf files a document under the module of the DocType in field.
func moduleOf(field string) func(map[string]any) (string, string) {
	return func(doc map[string]any) (string, string) { return "", str(doc, field) }
}

// ownModuleOr files a document under its own module, and one without a
// module of its own under the module of the DocType in field.
func ownModuleOr(field string) func(map[string]any) (string, string) {
	return func(doc map[string]any) (string, string) {
		if module := str(doc, "module"); module != "" {
			return module, ""
		}
		return "", str(doc, field)
	}
}

// fixedModule files every document under module.
func fixedModule(module string) func(map[string]any) (string, string) {
	return func(map[string]any) (string, string) { return module, "" }
}

// serverScriptPlace files a Server Script under its own module. One without
// a module of its own goes under its reference DocType's module when it is
// a DocType Event script, and under the catch-all module otherwise.
func serverScriptPlace(doc map[string]any) (module, refDoctype string) {
	if module := str(doc, "module"); module != "" {
		return module, ""
	}
	if str(doc, "script_type") == "DocType Event" {
		return "", str(doc, "reference_doctype")
	}
	return "", ""
}

func str(doc map[string]any, key string) string {
	s, _ := doc[key].(string)
	return s
}

// registry declares every entity type, shipped ones first in the order the
// fetch runs them.
var registry = []EntityDef{
	{
		Type: EntityDocType, Doctype: "DocType", Label: "DocTypes", Shipped: true,
		ListFilters: map[string]any{"custom": 1}, Place: ownModule, PlaceFields: []string{"module"},
		FolderPerDoc: true, RowNoun: "field", Style: StyleDocType,
		Setting:   func(e *sitetoml.Entities) *bool { return &e.DocType },
		PushStage: stageDocType,
	},
	{
		Type: EntityCustomField, Doctype: "Custom Field", Label: "Custom Fields", Shipped: true,
		ListFilters: map[string]any{"is_system_generated": 0}, Place: moduleOf("dt"),
		PlaceFields: []string{"dt"}, RowsKey: "custom_fields", RowTarget: "dt", Style: StyleCustomField,
		Setting:   func(e *sitetoml.Entities) *bool { return &e.CustomField },
		PushStage: stageDefault,
	},
	{
		Type: EntityPropertySetter, Doctype: "Property Setter", Label: "Property Setters", Shipped: true,
		Place: moduleOf("doc_type"), PlaceFields: []string{"doc_type"},
		RowsKey: "property_setters", RowTarget: "doc_type", Style: StylePropertySetter,
		Setting:   func(e *sitetoml.Entities) *bool { return &e.PropertySetter },
		PushStage: stageDefault,
	},
	{
		Type: EntityClientScript, Doctype: "Client Script", Label: "Client Scripts", Shipped: true,
		Place: ownModuleOr("dt"), PlaceFields: []string{"module", "dt"}, Style: StyleClientScript,
		CodeFields: []CodeField{{"script", ".js"}},
		Setting:    func(e *sitetoml.Entities) *bool { return &e.ClientScript },
		PushStage:  stageDefault,
	},
	{
		Type: EntityServerScript, Doctype: "Server Script", Label: "Server Scripts", Shipped: true,
		Place: serverScriptPlace, PlaceFields: []string{"module", "script_type", "reference_doctype"},
		CodeFields: []CodeField{{"script", ".py"}},
		Style:      StyleServerScript,
		Setting:    func(e *sitetoml.Entities) *bool { return &e.ServerScript },
		PushStage:  stageDefault,
	},
	{
		Type: EntityReport, Doctype: "Report", Label: "Reports", Shipped: true,
		ListFilters: map[string]any{"is_standard": "No"}, Place: ownModuleOr("ref_doctype"),
		PlaceFields: []string{"module", "ref_doctype"}, FolderPerDoc: true,
		CodeFields: []CodeField{{"report_script", ".py"}, {"javascript", ".js"}, {"query", ".sql"}},
		RowNoun:    "column", Style: StyleReport,
		Setting:   func(e *sitetoml.Entities) *bool { return &e.Report },
		PushStage: stageDefault,
	},
	{
		Type: EntityPrintFormat, Doctype: "Print Format", Label: "Print Formats", Shipped: true,
		ListFilters: map[string]any{"standard": "No"}, Place: ownModuleOr("doc_type"),
		PlaceFields: []string{"module", "doc_type"},
		CodeFields:  []CodeField{{"html", ".html"}, {"css", ".css"}},
		Setting:     func(e *sitetoml.Entities) *bool { return &e.PrintFormat },
		PushStage:   stageDefault,
	},
	{
		Type: EntityWorkflow, Doctype: "Workflow", Label: "Workflows", Shipped: true,
		Place: moduleOf("document_type"), PlaceFields: []string{"document_type"},
		RowNoun: "state", Style: StyleWorkflow,
		Setting:   func(e *sitetoml.Entities) *bool { return &e.Workflow },
		PushStage: stageDefault,
	},
	{
		Type: EntityNotification, Doctype: "Notification", Label: "Notifications", Shipped: true,
		Place: ownModuleOr("document_type"), PlaceFields: []string{"module", "document_type"},
		Style:     StyleNotification,
		Setting:   func(e *sitetoml.Entities) *bool { return &e.Notification },
		PushStage: stageDefault,
	},
	{
		Type: EntityLetterHead, Doctype: "Letter Head", Label: "Letter Heads", Shipped: true,
		Place:     fixedModule("Custom"),
		Setting:   func(e *sitetoml.Entities) *bool { return &e.LetterHead },
		PushStage: stageDefault,
	},
	flowRow(EntityFlowAgent, "Flow Agent", "Flow Agents", stageAgent,
		[]CodeField{{"instructions", ".instructions.jinja"}}, []string{"is_system_generated", "app"},
		func(e *sitetoml.Entities) *bool { return &e.FlowAgent }),
	flowRow(EntityFlowTool, "Flow Tool", "Flow Tools", stageDefault,
		[]CodeField{{"code", ".py"}}, []string{"is_system_generated"},
		func(e *sitetoml.Entities) *bool { return &e.FlowTool }),
	flowRow(EntityFlowTrigger, "Flow Trigger", "Flow Triggers", stageTrigger,
		[]CodeField{{"condition", ".condition.py"}, {"prompt_template", ".prompt.jinja"}},
		[]string{"last_fired_at", "is_system_generated", "app"},
		func(e *sitetoml.Entities) *bool { return &e.FlowTrigger }),
	flowRow(EntityFlowSkill, "Flow Skill", "Flow Skills", stageDefault,
		[]CodeField{{"instructions", ".instructions.jinja"}}, []string{"is_system_generated", "app"},
		func(e *sitetoml.Entities) *bool { return &e.FlowSkill }),
	{
		Type: EntityWorkspace, Doctype: "Workspace", Label: "Workspaces",
		Setting:   func(e *sitetoml.Entities) *bool { return &e.Workspace },
		PushStage: stageDefault,
	},
	{
		Type: EntityWebTemplate, Doctype: "Web Template", Label: "Web Templates",
		Setting:   func(e *sitetoml.Entities) *bool { return &e.WebTemplate },
		PushStage: stageDefault,
	},
	{
		Type: EntityNumberCard, Doctype: "Number Card", Label: "Number Cards",
		Setting:   func(e *sitetoml.Entities) *bool { return &e.NumberCard },
		PushStage: stageDefault,
	},
	{
		Type: EntityDashboard, Doctype: "Dashboard", Label: "Dashboards",
		Setting:   func(e *sitetoml.Entities) *bool { return &e.Dashboard },
		PushStage: stageDefault,
	},
	{
		Type: EntityDashboardChart, Doctype: "Dashboard Chart", Label: "Dashboard Charts",
		Setting:   func(e *sitetoml.Entities) *bool { return &e.DashboardChart },
		PushStage: stageDefault,
	},
}

// Entities returns every declared entity type, in registry order.
func Entities() []EntityDef {
	return append([]EntityDef(nil), registry...)
}

// Lookup returns the declaration of et.
func Lookup(et EntityType) (EntityDef, bool) {
	for _, def := range registry {
		if def.Type == et {
			return def, true
		}
	}
	return EntityDef{}, false
}

// ByDoctype returns the declaration of the entity type of a Frappe doctype.
func ByDoctype(doctype string) (EntityDef, bool) {
	for _, def := range registry {
		if def.Doctype == doctype {
			return def, true
		}
	}
	return EntityDef{}, false
}

// Enabled reports whether cfg turns on the sync of et. An undeclared type
// is never on.
func Enabled(cfg *SiteConfig, et EntityType) bool {
	def, ok := Lookup(et)
	return ok && *def.Setting(&cfg.Sync.Entities)
}
