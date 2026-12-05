/*
Copyright © 2025 Gavin <me@gavv.in>

Fetcher for syncing entity customizations from remote Frappe sites.
*/

package history

import (
	"context"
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
func (f *Fetcher) getDocTypeModule(ctx context.Context, doctype string) string {
	if doctype == "" {
		return "_"
	}

	// Check cache first
	if module, exists := f.docTypeModules[doctype]; exists {
		return module
	}

	// Fetch from server
	modules, err := f.Client.GetDocTypeModules(ctx, []string{doctype})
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
func (f *Fetcher) prefetchDocTypeModules(ctx context.Context, doctypes []string) {
	if len(doctypes) == 0 {
		return
	}

	modules, err := f.Client.GetDocTypeModules(ctx, doctypes)
	if err != nil {
		return
	}

	for dt, mod := range modules {
		f.docTypeModules[dt] = mod
	}
}

// FetchAll fetches all enabled entity types
func (f *Fetcher) FetchAll(ctx context.Context) (*site.FetchResult, error) {
	result := &site.FetchResult{
		Entities: []site.Entity{},
		Modules:  make(map[string]site.ModuleInfo),
		Apps:     make(map[string]site.AppInfo),
	}

	f.incomplete, f.moduleLookupFailed = nil, nil

	result.FrappeVer = f.frappeVersion(ctx)
	f.discoverModules(ctx, result)
	f.discoverApps(ctx, result)

	for _, step := range f.entityFetches() {
		if !step.enabled {
			continue
		}
		entities, err := step.fetch(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch %s: %w", step.what, err)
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

// frappeVersion returns the site's Frappe version, or "unknown": the fetch
// goes on without it.
func (f *Fetcher) frappeVersion(ctx context.Context) string {
	version, err := f.Client.GetFrappeVersion(ctx)
	if err != nil {
		return "unknown"
	}
	return version
}

// discoverModules records the site's modules and whether each is synced.
// A failed lookup leaves them out.
func (f *Fetcher) discoverModules(ctx context.Context, result *site.FetchResult) {
	modules, err := f.Client.GetModules(ctx)
	if err != nil {
		return
	}
	for _, mod := range modules {
		name := getString(mod, "name")
		if name != "" {
			result.Modules[name] = site.ModuleInfo{
				App:  getString(mod, "app_name"),
				Sync: f.shouldSyncModule(name),
			}
		}
	}
}

// discoverApps records the site's installed apps. A failed lookup leaves
// them out.
func (f *Fetcher) discoverApps(ctx context.Context, result *site.FetchResult) {
	apps, err := f.Client.GetInstalledApps(ctx)
	if err != nil {
		return
	}
	for _, app := range apps {
		name := getString(app, "app_name")
		if name != "" {
			result.Apps[name] = site.AppInfo{Version: getString(app, "app_version")}
		}
	}
}

// entityFetch is the fetch of one entity type.
type entityFetch struct {
	enabled bool
	what    string
	fetch   func(context.Context) ([]site.Entity, error)
}

// entityFetches lists the fetch of every entity type, in the order the
// fetch runs them.
func (f *Fetcher) entityFetches() []entityFetch {
	on := f.Config.Sync.Entities
	return []entityFetch{
		{on.DocType, "custom doctypes", f.fetchCustomDocTypes},
		{on.CustomField, "custom fields", f.fetchCustomFields},
		{on.PropertySetter, "property setters", f.fetchPropertySetters},
		{on.ClientScript, "client scripts", f.fetchClientScripts},
		{on.ServerScript, "server scripts", f.fetchServerScripts},
		{on.Report, "reports", f.fetchReports},
		{on.PrintFormat, "print formats", f.fetchPrintFormats},
		{on.Workflow, "workflows", f.fetchWorkflows},
		{on.Notification, "notifications", f.fetchNotifications},
		{on.LetterHead, "letter heads", f.fetchLetterHeads},
	}
}

// fetchCustomDocTypes fetches custom DocTypes (custom=1)
func (f *Fetcher) fetchCustomDocTypes(ctx context.Context) ([]site.Entity, error) {
	docs, err := f.Client.GetAll(ctx, "DocType", map[string]any{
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
		fullDoc, err := f.Client.GetDoc(ctx, "DocType", name)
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
func (f *Fetcher) fetchCustomFields(ctx context.Context) ([]site.Entity, error) {
	docs, err := f.Client.GetAll(ctx, "Custom Field", map[string]any{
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
	f.prefetchDocTypeModules(ctx, targetDocTypes)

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
		module := f.getDocTypeModule(ctx, dt)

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
func (f *Fetcher) fetchPropertySetters(ctx context.Context) ([]site.Entity, error) {
	docs, err := f.Client.GetAll(ctx, "Property Setter", nil, []string{"*"})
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
	f.prefetchDocTypeModules(ctx, targetDocTypes)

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
		module := f.getDocTypeModule(ctx, dt)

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
func (f *Fetcher) fetchClientScripts(ctx context.Context) ([]site.Entity, error) {
	docs, err := f.Client.GetAll(ctx, "Client Script", nil, []string{"*"})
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
	f.prefetchDocTypeModules(ctx, targetDocTypes)

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		// Get full document
		fullDoc, err := f.Client.GetDoc(ctx, "Client Script", name)
		if err != nil {
			f.skip(site.EntityClientScript, name, err)
			continue
		}

		// Use the target DocType's module (from dt field)
		targetDocType := getString(fullDoc, "dt")
		module := f.getDocTypeModule(ctx, targetDocType)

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
func (f *Fetcher) fetchServerScripts(ctx context.Context) ([]site.Entity, error) {
	docs, err := f.Client.GetAll(ctx, "Server Script", nil, []string{"*"})
	if err != nil {
		return nil, err
	}

	f.prefetchDocTypeModules(ctx, eventScriptTargets(docs))

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		fullDoc, err := f.Client.GetDoc(ctx, "Server Script", name)
		if err != nil {
			f.skip(site.EntityServerScript, name, err)
			continue
		}

		module := f.serverScriptModule(ctx, fullDoc)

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

// eventScriptTargets returns the reference doctypes of the DocType Event
// scripts in docs.
func eventScriptTargets(docs []map[string]any) []string {
	var targets []string
	for _, doc := range docs {
		if getString(doc, "script_type") != "DocType Event" {
			continue
		}
		if dt := getString(doc, "reference_doctype"); dt != "" {
			targets = append(targets, dt)
		}
	}
	return targets
}

// serverScriptModule is the module a Server Script is exported under: a
// DocType Event script takes its reference doctype's module, any other
// (Scheduler Event, API, Permission Query) its own, or the catch-all.
func (f *Fetcher) serverScriptModule(ctx context.Context, doc map[string]any) string {
	if getString(doc, "script_type") == "DocType Event" {
		return f.getDocTypeModule(ctx, getString(doc, "reference_doctype"))
	}
	if module := getString(doc, "module"); module != "" {
		return module
	}
	return "_"
}

// fetchReports fetches custom Reports (is_standard="No")
func (f *Fetcher) fetchReports(ctx context.Context) ([]site.Entity, error) {
	docs, err := f.Client.GetAll(ctx, "Report", map[string]any{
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
	f.prefetchDocTypeModules(ctx, targetDocTypes)

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		fullDoc, err := f.Client.GetDoc(ctx, "Report", name)
		if err != nil {
			f.skip(site.EntityReport, name, err)
			continue
		}

		// Use the target DocType's module (ref_doctype field)
		targetDocType := getString(fullDoc, "ref_doctype")
		module := f.getDocTypeModule(ctx, targetDocType)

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
func (f *Fetcher) fetchPrintFormats(ctx context.Context) ([]site.Entity, error) {
	docs, err := f.Client.GetAll(ctx, "Print Format", map[string]any{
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
	f.prefetchDocTypeModules(ctx, targetDocTypes)

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		fullDoc, err := f.Client.GetDoc(ctx, "Print Format", name)
		if err != nil {
			f.skip(site.EntityPrintFormat, name, err)
			continue
		}

		// Use the target DocType's module
		targetDocType := getString(fullDoc, "doc_type")
		module := f.getDocTypeModule(ctx, targetDocType)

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
func (f *Fetcher) fetchWorkflows(ctx context.Context) ([]site.Entity, error) {
	docs, err := f.Client.GetAll(ctx, "Workflow", nil, []string{"name", "document_type"})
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
	f.prefetchDocTypeModules(ctx, targetDocTypes)

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		fullDoc, err := f.Client.GetDoc(ctx, "Workflow", name)
		if err != nil {
			f.skip(site.EntityWorkflow, name, err)
			continue
		}

		// Use the target DocType's module
		targetDocType := getString(fullDoc, "document_type")
		module := f.getDocTypeModule(ctx, targetDocType)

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
func (f *Fetcher) fetchNotifications(ctx context.Context) ([]site.Entity, error) {
	docs, err := f.Client.GetAll(ctx, "Notification", nil, []string{"name", "document_type"})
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
	f.prefetchDocTypeModules(ctx, targetDocTypes)

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		fullDoc, err := f.Client.GetDoc(ctx, "Notification", name)
		if err != nil {
			f.skip(site.EntityNotification, name, err)
			continue
		}

		// Use the target DocType's module
		targetDocType := getString(fullDoc, "document_type")
		module := f.getDocTypeModule(ctx, targetDocType)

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
func (f *Fetcher) fetchLetterHeads(ctx context.Context) ([]site.Entity, error) {
	docs, err := f.Client.GetAll(ctx, "Letter Head", nil, []string{"name"})
	if err != nil {
		return nil, err
	}

	var entities []site.Entity
	for _, doc := range docs {
		name := getString(doc, "name")
		if name == "" {
			continue
		}

		fullDoc, err := f.Client.GetDoc(ctx, "Letter Head", name)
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
