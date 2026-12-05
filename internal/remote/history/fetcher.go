/*
Copyright © 2025 Gavin <me@gavv.in>

Fetcher for syncing entity customizations from remote Frappe sites.
*/
package history

import (
	"fmt"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// Fetcher handles fetching entities from a remote site
type Fetcher struct {
	Client         *site.Client
	Config         *site.SiteConfig
	docTypeModules map[string]string // Cache of doctype -> module mappings
	incomplete     map[site.EntityType][]string
	// moduleLookupFailed names the DocTypes whose module could not be read;
	// what belongs to them was placed under the catch-all module.
	moduleLookupFailed []string
}

// skip records a document the fetch listed but could not read: the fetch of
// its entity type is incomplete, so its absence proves nothing.
func (f *Fetcher) skip(et site.EntityType, name string, err error) {
	if f.incomplete == nil {
		f.incomplete = make(map[site.EntityType][]string)
	}
	f.incomplete[et] = append(f.incomplete[et], fmt.Sprintf("%s (%v)", name, err))
}

// NewFetcher creates a new entity fetcher
func NewFetcher(client *site.Client, config *site.SiteConfig) *Fetcher {
	return &Fetcher{
		Client:         client,
		Config:         config,
		docTypeModules: make(map[string]string),
	}
}

// getDocTypeModule returns the module for a given doctype, fetching if needed
func (f *Fetcher) getDocTypeModule(doctype string) string {
	if doctype == "" {
		return "_"
	}

	// Check cache first
	if module, exists := f.docTypeModules[doctype]; exists {
		return module
	}

	// Fetch from server
	modules, err := f.Client.GetDocTypeModules([]string{doctype})
	if err != nil {
		f.docTypeModules[doctype] = "_"
		f.moduleLookupFailed = append(f.moduleLookupFailed, fmt.Sprintf("%s (%v)", doctype, err))
		return "_"
	}

	if module, exists := modules[doctype]; exists {
		f.docTypeModules[doctype] = module
		return module
	}

	f.docTypeModules[doctype] = "_"
	return "_"
}

// prefetchDocTypeModules fetches modules for all given doctypes in one request
func (f *Fetcher) prefetchDocTypeModules(doctypes []string) {
	if len(doctypes) == 0 {
		return
	}

	modules, err := f.Client.GetDocTypeModules(doctypes)
	if err != nil {
		return
	}

	for dt, mod := range modules {
		f.docTypeModules[dt] = mod
	}
}

// FetchAll fetches all enabled entity types
func (f *Fetcher) FetchAll() (*site.FetchResult, error) {
	result := &site.FetchResult{
		Entities: []site.Entity{},
		Modules:  make(map[string]site.ModuleInfo),
		Apps:     make(map[string]site.AppInfo),
	}

	f.incomplete, f.moduleLookupFailed = nil, nil

	// Get Frappe version
	version, err := f.Client.GetFrappeVersion()
	if err != nil {
		// Non-fatal, continue without version
		version = "unknown"
	}
	result.FrappeVer = version

	// Get modules
	modules, err := f.Client.GetModules()
	if err == nil {
		for _, mod := range modules {
			name := getString(mod, "name")
			appName := getString(mod, "app_name")
			if name != "" {
				result.Modules[name] = site.ModuleInfo{
					App:  appName,
					Sync: f.shouldSyncModule(name),
				}
			}
		}
	}

	// Get apps
	apps, err := f.Client.GetInstalledApps()
	if err == nil {
		for _, app := range apps {
			name := getString(app, "app_name")
			version := getString(app, "app_version")
			if name != "" {
				result.Apps[name] = site.AppInfo{Version: version}
			}
		}
	}

	// Fetch each entity type
	if f.Config.Sync.Entities.DocType {
		entities, err := f.fetchCustomDocTypes()
		if err != nil {
			return nil, fmt.Errorf("failed to fetch custom doctypes: %w", err)
		}
		result.Entities = append(result.Entities, entities...)
	}

	if f.Config.Sync.Entities.CustomField {
		entities, err := f.fetchCustomFields()
		if err != nil {
			return nil, fmt.Errorf("failed to fetch custom fields: %w", err)
		}
		result.Entities = append(result.Entities, entities...)
	}

	if f.Config.Sync.Entities.PropertySetter {
		entities, err := f.fetchPropertySetters()
		if err != nil {
			return nil, fmt.Errorf("failed to fetch property setters: %w", err)
		}
		result.Entities = append(result.Entities, entities...)
	}

	if f.Config.Sync.Entities.ClientScript {
		entities, err := f.fetchClientScripts()
		if err != nil {
			return nil, fmt.Errorf("failed to fetch client scripts: %w", err)
		}
		result.Entities = append(result.Entities, entities...)
	}

	if f.Config.Sync.Entities.ServerScript {
		entities, err := f.fetchServerScripts()
		if err != nil {
			return nil, fmt.Errorf("failed to fetch server scripts: %w", err)
		}
		result.Entities = append(result.Entities, entities...)
	}

	if f.Config.Sync.Entities.Report {
		entities, err := f.fetchReports()
		if err != nil {
			return nil, fmt.Errorf("failed to fetch reports: %w", err)
		}
		result.Entities = append(result.Entities, entities...)
	}

	if f.Config.Sync.Entities.PrintFormat {
		entities, err := f.fetchPrintFormats()
		if err != nil {
			return nil, fmt.Errorf("failed to fetch print formats: %w", err)
		}
		result.Entities = append(result.Entities, entities...)
	}

	if f.Config.Sync.Entities.Workflow {
		entities, err := f.fetchWorkflows()
		if err != nil {
			return nil, fmt.Errorf("failed to fetch workflows: %w", err)
		}
		result.Entities = append(result.Entities, entities...)
	}

	if f.Config.Sync.Entities.Notification {
		entities, err := f.fetchNotifications()
		if err != nil {
			return nil, fmt.Errorf("failed to fetch notifications: %w", err)
		}
		result.Entities = append(result.Entities, entities...)
	}

	if f.Config.Sync.Entities.LetterHead {
		entities, err := f.fetchLetterHeads()
		if err != nil {
			return nil, fmt.Errorf("failed to fetch letter heads: %w", err)
		}
		result.Entities = append(result.Entities, entities...)
	}

	// Paths come from site-controlled names: refuse the whole fetch rather
	// than write (or later remove) anything outside the export.
	if err := export.CheckEntityPaths(result.Entities); err != nil {
		return nil, err
	}
	result.Incomplete = f.incomplete
	result.ModuleLookupFailed = f.moduleLookupFailed

	return result, nil
}

// fetchCustomDocTypes fetches custom DocTypes (custom=1)
func (f *Fetcher) fetchCustomDocTypes() ([]site.Entity, error) {
	docs, err := f.Client.GetAll("DocType", map[string]any{
		"custom": 1,
	}, []string{"name", "module"})
	if err != nil {
		return nil, err
	}

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		// Get full document
		fullDoc, err := f.Client.GetDoc("DocType", name)
		if err != nil {
			f.skip(site.EntityDocType, name, err)
			continue // Skip on error
		}

		module := getString(fullDoc, "module")
		if module == "" {
			module = "_" // Catch-all
		}

		entities = append(entities, site.Entity{
			Type:     site.EntityDocType,
			Name:     name,
			Module:   module,
			Data:     fullDoc,
			FilePath: export.FilePath(site.EntityDocType, name, module),
		})
	}

	return entities, nil
}

// fetchCustomFields fetches Custom Fields (is_system_generated=0)
func (f *Fetcher) fetchCustomFields() ([]site.Entity, error) {
	docs, err := f.Client.GetAll("Custom Field", map[string]any{
		"is_system_generated": 0,
	}, []string{"*"})
	if err != nil {
		return nil, err
	}

	// Collect target doctypes and prefetch their modules
	var targetDocTypes []string
	for _, doc := range docs {
		if dt := getString(doc, "dt"); dt != "" {
			targetDocTypes = append(targetDocTypes, dt)
		}
	}
	f.prefetchDocTypeModules(targetDocTypes)

	// Group by target doctype
	byDocType := make(map[string][]map[string]any)

	for _, doc := range docs {
		dt := getString(doc, "dt")
		if dt == "" {
			continue
		}
		byDocType[dt] = append(byDocType[dt], doc)
	}

	var entities []site.Entity
	for dt, fields := range byDocType {
		// Use the target DocType's module
		module := f.getDocTypeModule(dt)

		// Create combined document
		combined := map[string]any{
			"doctype":       dt,
			"custom_fields": fields,
		}

		entities = append(entities, site.Entity{
			Type:     site.EntityCustomField,
			Name:     dt,
			Module:   module,
			Data:     combined,
			FilePath: export.FilePath(site.EntityCustomField, dt, module),
		})
	}

	return entities, nil
}

// fetchPropertySetters fetches Property Setters
func (f *Fetcher) fetchPropertySetters() ([]site.Entity, error) {
	docs, err := f.Client.GetAll("Property Setter", nil, []string{"*"})
	if err != nil {
		return nil, err
	}

	// Collect target doctypes and prefetch their modules
	var targetDocTypes []string
	for _, doc := range docs {
		if dt := getString(doc, "doc_type"); dt != "" {
			targetDocTypes = append(targetDocTypes, dt)
		}
	}
	f.prefetchDocTypeModules(targetDocTypes)

	// Group by target doctype
	byDocType := make(map[string][]map[string]any)

	for _, doc := range docs {
		dt := getString(doc, "doc_type")
		if dt == "" {
			continue
		}
		byDocType[dt] = append(byDocType[dt], doc)
	}

	var entities []site.Entity
	for dt, setters := range byDocType {
		// Use the target DocType's module
		module := f.getDocTypeModule(dt)

		combined := map[string]any{
			"doctype":          dt,
			"property_setters": setters,
		}

		entities = append(entities, site.Entity{
			Type:     site.EntityPropertySetter,
			Name:     dt,
			Module:   module,
			Data:     combined,
			FilePath: export.FilePath(site.EntityPropertySetter, dt, module),
		})
	}

	return entities, nil
}

// fetchClientScripts fetches Client Scripts
func (f *Fetcher) fetchClientScripts() ([]site.Entity, error) {
	docs, err := f.Client.GetAll("Client Script", nil, []string{"*"})
	if err != nil {
		return nil, err
	}

	// Collect target doctypes (dt field) and prefetch their modules
	var targetDocTypes []string
	for _, doc := range docs {
		if dt := getString(doc, "dt"); dt != "" {
			targetDocTypes = append(targetDocTypes, dt)
		}
	}
	f.prefetchDocTypeModules(targetDocTypes)

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		// Get full document
		fullDoc, err := f.Client.GetDoc("Client Script", name)
		if err != nil {
			f.skip(site.EntityClientScript, name, err)
			continue
		}

		// Use the target DocType's module (from dt field)
		targetDocType := getString(fullDoc, "dt")
		module := f.getDocTypeModule(targetDocType)

		entities = append(entities, site.Entity{
			Type:     site.EntityClientScript,
			Name:     name,
			Module:   module,
			Data:     fullDoc,
			FilePath: export.FilePath(site.EntityClientScript, name, module),
		})
	}

	return entities, nil
}

// fetchServerScripts fetches Server Scripts
func (f *Fetcher) fetchServerScripts() ([]site.Entity, error) {
	docs, err := f.Client.GetAll("Server Script", nil, []string{"*"})
	if err != nil {
		return nil, err
	}

	// Collect reference doctypes for DocType Event scripts
	var targetDocTypes []string
	for _, doc := range docs {
		scriptType := getString(doc, "script_type")
		if scriptType == "DocType Event" {
			if dt := getString(doc, "reference_doctype"); dt != "" {
				targetDocTypes = append(targetDocTypes, dt)
			}
		}
	}
	f.prefetchDocTypeModules(targetDocTypes)

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		fullDoc, err := f.Client.GetDoc("Server Script", name)
		if err != nil {
			f.skip(site.EntityServerScript, name, err)
			continue
		}

		// Determine module based on script type
		var module string
		scriptType := getString(fullDoc, "script_type")

		if scriptType == "DocType Event" {
			// Use the reference doctype's module
			refDoctype := getString(fullDoc, "reference_doctype")
			module = f.getDocTypeModule(refDoctype)
		} else {
			// For other types (Scheduler Event, API, Permission Query), use script's own module
			module = getString(fullDoc, "module")
			if module == "" {
				module = "_"
			}
		}

		entities = append(entities, site.Entity{
			Type:     site.EntityServerScript,
			Name:     name,
			Module:   module,
			Data:     fullDoc,
			FilePath: export.FilePath(site.EntityServerScript, name, module),
		})
	}

	return entities, nil
}

// fetchReports fetches custom Reports (is_standard="No")
func (f *Fetcher) fetchReports() ([]site.Entity, error) {
	docs, err := f.Client.GetAll("Report", map[string]any{
		"is_standard": "No",
	}, []string{"name", "module", "ref_doctype"})
	if err != nil {
		return nil, err
	}

	// Collect target doctypes and prefetch their modules
	var targetDocTypes []string
	for _, doc := range docs {
		if dt := getString(doc, "ref_doctype"); dt != "" {
			targetDocTypes = append(targetDocTypes, dt)
		}
	}
	f.prefetchDocTypeModules(targetDocTypes)

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		fullDoc, err := f.Client.GetDoc("Report", name)
		if err != nil {
			f.skip(site.EntityReport, name, err)
			continue
		}

		// Use the target DocType's module (ref_doctype field)
		targetDocType := getString(fullDoc, "ref_doctype")
		module := f.getDocTypeModule(targetDocType)

		entities = append(entities, site.Entity{
			Type:     site.EntityReport,
			Name:     name,
			Module:   module,
			Data:     fullDoc,
			FilePath: export.FilePath(site.EntityReport, name, module),
		})
	}

	return entities, nil
}

// fetchPrintFormats fetches custom Print Formats (standard="No")
func (f *Fetcher) fetchPrintFormats() ([]site.Entity, error) {
	docs, err := f.Client.GetAll("Print Format", map[string]any{
		"standard": "No",
	}, []string{"name", "module", "doc_type"})
	if err != nil {
		return nil, err
	}

	// Collect target doctypes and prefetch their modules
	var targetDocTypes []string
	for _, doc := range docs {
		if dt := getString(doc, "doc_type"); dt != "" {
			targetDocTypes = append(targetDocTypes, dt)
		}
	}
	f.prefetchDocTypeModules(targetDocTypes)

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		fullDoc, err := f.Client.GetDoc("Print Format", name)
		if err != nil {
			f.skip(site.EntityPrintFormat, name, err)
			continue
		}

		// Use the target DocType's module
		targetDocType := getString(fullDoc, "doc_type")
		module := f.getDocTypeModule(targetDocType)

		entities = append(entities, site.Entity{
			Type:     site.EntityPrintFormat,
			Name:     name,
			Module:   module,
			Data:     fullDoc,
			FilePath: export.FilePath(site.EntityPrintFormat, name, module),
		})
	}

	return entities, nil
}

// fetchWorkflows fetches Workflows
func (f *Fetcher) fetchWorkflows() ([]site.Entity, error) {
	docs, err := f.Client.GetAll("Workflow", nil, []string{"name", "document_type"})
	if err != nil {
		return nil, err
	}

	// Collect target doctypes and prefetch their modules
	var targetDocTypes []string
	for _, doc := range docs {
		if dt := getString(doc, "document_type"); dt != "" {
			targetDocTypes = append(targetDocTypes, dt)
		}
	}
	f.prefetchDocTypeModules(targetDocTypes)

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		fullDoc, err := f.Client.GetDoc("Workflow", name)
		if err != nil {
			f.skip(site.EntityWorkflow, name, err)
			continue
		}

		// Use the target DocType's module
		targetDocType := getString(fullDoc, "document_type")
		module := f.getDocTypeModule(targetDocType)

		entities = append(entities, site.Entity{
			Type:     site.EntityWorkflow,
			Name:     name,
			Module:   module,
			Data:     fullDoc,
			FilePath: export.FilePath(site.EntityWorkflow, name, module),
		})
	}

	return entities, nil
}

// fetchNotifications fetches Notifications
func (f *Fetcher) fetchNotifications() ([]site.Entity, error) {
	docs, err := f.Client.GetAll("Notification", nil, []string{"name", "document_type"})
	if err != nil {
		return nil, err
	}

	// Collect target doctypes and prefetch their modules
	var targetDocTypes []string
	for _, doc := range docs {
		if dt := getString(doc, "document_type"); dt != "" {
			targetDocTypes = append(targetDocTypes, dt)
		}
	}
	f.prefetchDocTypeModules(targetDocTypes)

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		fullDoc, err := f.Client.GetDoc("Notification", name)
		if err != nil {
			f.skip(site.EntityNotification, name, err)
			continue
		}

		// Use the target DocType's module
		targetDocType := getString(fullDoc, "document_type")
		module := f.getDocTypeModule(targetDocType)

		entities = append(entities, site.Entity{
			Type:     site.EntityNotification,
			Name:     name,
			Module:   module,
			Data:     fullDoc,
			FilePath: export.FilePath(site.EntityNotification, name, module),
		})
	}

	return entities, nil
}

// fetchLetterHeads fetches Letter Heads
func (f *Fetcher) fetchLetterHeads() ([]site.Entity, error) {
	docs, err := f.Client.GetAll("Letter Head", nil, []string{"name"})
	if err != nil {
		return nil, err
	}

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		fullDoc, err := f.Client.GetDoc("Letter Head", name)
		if err != nil {
			f.skip(site.EntityLetterHead, name, err)
			continue
		}

		// Letter Heads don't have module, use Custom
		module := "Custom"

		entities = append(entities, site.Entity{
			Type:     site.EntityLetterHead,
			Name:     name,
			Module:   module,
			Data:     fullDoc,
			FilePath: export.FilePath(site.EntityLetterHead, name, module),
		})
	}

	return entities, nil
}

// shouldSyncModule checks if a module should be synced
func (f *Fetcher) shouldSyncModule(module string) bool {
	if info, exists := f.Config.Modules[module]; exists {
		return info.Sync
	}
	// Default: sync if it's Custom or catch-all
	return module == "Custom" || module == "_"
}
