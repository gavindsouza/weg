/*
Copyright © 2025 Gavin <me@gavv.in>

Fetcher for syncing entity customizations from remote Frappe sites.
*/

package history

import (
	"context"
	"fmt"
	"maps"
	"strings"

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
	// lists says, per DocType, whether the API user can list it: the 404
	// rule's evidence, shared by the fetch and PlanStale.
	lists *listCheck
	// deletedDuringFetch names the documents listed and then answering 404
	// while their DocType lists: deleted while the fetch ran.
	deletedDuringFetch []string

	// meta holds the doctype metas a replay has read (fieldTypes);
	// metaFailed and metaUnread the doctypes whose meta could not be read,
	// metaUnread with the reason, in the order they were met.
	meta       map[string]site.Meta
	metaFailed map[string]bool
	metaUnread []string

	// presenceChecked says checkPresence has run; absent names the
	// doctypes of enabled types the site does not have, and presenceErr
	// why the site could not be asked.
	presenceChecked bool
	absent          map[string]bool
	presenceErr     error
}

// skip records a document the fetch listed but could not read: the fetch of
// its entity type is incomplete, so its absence proves nothing.
func (f *Fetcher) skip(et site.EntityType, name string, err error) {
	if f.incomplete == nil {
		f.incomplete = make(map[site.EntityType][]string)
	}
	f.incomplete[et] = append(f.incomplete[et], fmt.Sprintf("%s (%v)", name, err))
}

// listing returns the fetcher's DocType list check, made on first use.
func (f *Fetcher) listing() *listCheck {
	if f.lists == nil {
		f.lists = newListCheck(f.Client)
	}
	return f.lists
}

// NewFetcher creates a new entity fetcher
func NewFetcher(client *site.Client, config *site.SiteConfig) *Fetcher {
	return &Fetcher{
		Client:         client,
		Config:         config,
		docTypeModules: make(map[string]string),
	}
}

// Meta returns the site's meta of doctype, read once per Fetcher with its
// child tables' metas, and false when the site would not serve it.
func (f *Fetcher) Meta(ctx context.Context, doctype string) (site.Meta, bool) {
	return f.fieldTypes(ctx, doctype)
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

	f.incomplete, f.moduleLookupFailed, f.deletedDuringFetch = nil, nil, nil
	f.checkPresence(ctx)
	if f.presenceErr != nil {
		for _, def := range site.Entities() {
			if def.Presence == site.PresenceDocTypeListed && site.Enabled(f.Config, def.Type) {
				f.skip(def.Type, "every "+def.Doctype, f.presenceErr)
			}
		}
	}

	result.FrappeVer = f.frappeVersion(ctx)
	f.discoverModules(ctx, result)
	f.discoverApps(ctx, result)

	result.Secrets = make(map[site.EntityType]site.Secrets)
	for _, def := range f.entityFetches() {
		entities, err := f.fetchType(ctx, def)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch %s: %w", strings.ToLower(def.Label), err)
		}
		if !f.present(def) {
			continue
		}
		result.Entities = append(result.Entities, entities...)
		result.Secrets[def.Type] = f.secrets(ctx, def)
	}

	// Paths come from site-controlled names: refuse the whole fetch rather
	// than write (or later remove) anything outside the export.
	if err := export.CheckEntityPaths(result.Entities); err != nil {
		return nil, err
	}
	result.Incomplete = f.incomplete
	result.ModuleLookupFailed = f.moduleLookupFailed
	result.DeletedDuringFetch = f.deletedDuringFetch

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

// discoverModules records the site's modules and their apps. A failed
// lookup leaves them out.
func (f *Fetcher) discoverModules(ctx context.Context, result *site.FetchResult) {
	modules, err := f.Client.GetModules(ctx)
	if err != nil {
		return
	}
	for _, mod := range modules {
		name := getString(mod, "name")
		if name != "" {
			result.Modules[name] = site.ModuleInfo{App: getString(mod, "app_name")}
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

// entityFetches returns the entity types the fetch runs, in registry
// order: every shipped type the site config turns on and the site has.
func (f *Fetcher) entityFetches() []site.EntityDef {
	var defs []site.EntityDef
	for _, def := range site.Entities() {
		if def.Shipped && site.Enabled(f.Config, def.Type) && f.present(def) {
			defs = append(defs, def)
		}
	}
	return defs
}

// fetchType fetches every exported document of one entity type: it lists
// them with the registry's filter, reads each one inside [scope] modules in
// full and files it under the module the registry's placement gives. A type
// exported as rows of one file per DocType is fetched by fetchRows.
func (f *Fetcher) fetchType(ctx context.Context, def site.EntityDef) ([]site.Entity, error) {
	if def.RowsKey != "" {
		return f.fetchRows(ctx, def)
	}
	docs, err := f.Client.GetAll(ctx, def.Doctype, def.ListFilters, append([]string{"name"}, def.PlaceFields...))
	if site.IsNotFound(err) && def.Presence == site.PresenceDocTypeListed {
		f.markAbsent(def)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	f.listing().listed(def.Doctype)

	var refs []string
	for _, doc := range docs {
		if _, ref := def.Place(doc); ref != "" {
			refs = append(refs, ref)
		}
	}
	f.prefetchDocTypeModules(ctx, refs)

	var entities []site.Entity
	for _, doc := range docs {
		if name := getString(doc, "name"); name != "" && f.listedInScope(ctx, def, doc) {
			if e, ok := f.fetchDoc(ctx, def, name); ok {
				entities = append(entities, e)
			}
		}
	}
	return entities, nil
}

// fetchDoc reads one listed document in full and files it. It reports
// false for a document deleted since it was listed, one it could not read
// (recorded with skip) and one its full copy files outside [scope] modules.
func (f *Fetcher) fetchDoc(ctx context.Context, def site.EntityDef, name string) (site.Entity, bool) {
	e, ok, err := f.readDoc(ctx, def, name)
	if site.IsNotFound(err) && f.listing().canList(ctx, def.Doctype).kind == listable {
		f.deletedDuringFetch = append(f.deletedDuringFetch, fmt.Sprintf("%s %q", def.Doctype, name))
		return site.Entity{}, false
	}
	if err != nil {
		f.skip(def.Type, name, err)
		return site.Entity{}, false
	}
	return e, ok
}

// FetchDocument reads the document name of def in full and files it as a
// fetch does. It reports false, with no error, for a document the site
// does not have and one its copy files outside [scope] modules; any other
// failure to read it is the error.
func (f *Fetcher) FetchDocument(ctx context.Context, def site.EntityDef, name string) (site.Entity, bool, error) {
	e, ok, err := f.readDoc(ctx, def, name)
	if site.IsNotFound(err) {
		return site.Entity{}, false, nil
	}
	return e, ok, err
}

// readDoc reads one document in full and files it, reporting false for
// one its copy files outside [scope] modules.
func (f *Fetcher) readDoc(ctx context.Context, def site.EntityDef, name string) (site.Entity, bool, error) {
	fullDoc, err := f.Client.GetDoc(ctx, def.Doctype, name)
	if err != nil {
		return site.Entity{}, false, err
	}
	module := f.placeModule(ctx, def, fullDoc)
	if !f.scope().has(module) {
		return site.Entity{}, false, nil
	}
	return site.Entity{
		Type:     def.Type,
		Name:     name,
		Module:   module,
		Data:     fullDoc,
		FilePath: export.FilePath(def.Type, name, module),
	}, true, nil
}

// placeModule is the module a document is filed under, as the registry's
// Place gives it: its own module, else its reference DocType's module, else
// the catch-all "_".
func (f *Fetcher) placeModule(ctx context.Context, def site.EntityDef, doc map[string]any) string {
	module, ref := def.Place(doc)
	switch {
	case ref != "":
		return f.getDocTypeModule(ctx, ref)
	case module != "":
		return module
	}
	return "_"
}

// fetchRows fetches a type exported as rows of one file per DocType (Custom
// Fields, Property Setters): one entity per target DocType inside [scope]
// modules, named after it, holding its rows under def.RowsKey and filed
// under its module.
func (f *Fetcher) fetchRows(ctx context.Context, def site.EntityDef) ([]site.Entity, error) {
	return f.fetchRowsMatching(ctx, def, def.ListFilters)
}

// FetchRowsOf fetches the per-DocType file of a type exported as rows for
// the DocType target, as a fetch builds it: the site's rows of target
// under def.RowsKey, filed under target's module. A target the site has no
// rows of, or whose module lies outside [scope] modules, gives the entity
// without rows.
func (f *Fetcher) FetchRowsOf(ctx context.Context, def site.EntityDef, target string) (site.Entity, error) {
	filters := maps.Clone(def.ListFilters)
	if filters == nil {
		filters = map[string]any{}
	}
	filters[def.RowTarget] = target
	entities, err := f.fetchRowsMatching(ctx, def, filters)
	if err != nil {
		return site.Entity{}, err
	}
	for _, e := range entities {
		if e.Name == target {
			return e, nil
		}
	}
	module := f.getDocTypeModule(ctx, target)
	return site.Entity{
		Type: def.Type, Name: target, Module: module,
		Data:     map[string]any{"doctype": target, def.RowsKey: []map[string]any{}},
		FilePath: export.FilePath(def.Type, target, module),
	}, nil
}

// fetchRowsMatching is fetchRows over the rows filters match.
func (f *Fetcher) fetchRowsMatching(
	ctx context.Context, def site.EntityDef, filters map[string]any,
) ([]site.Entity, error) {
	docs, err := f.Client.GetAll(ctx, def.Doctype, filters, []string{"*"})
	if err != nil {
		return nil, err
	}
	f.listing().listed(def.Doctype)

	var refs, targets []string
	byTarget := make(map[string][]map[string]any)
	for _, doc := range docs {
		dt := getString(doc, def.RowTarget)
		if dt == "" {
			continue
		}
		refs = append(refs, dt)
		if _, seen := byTarget[dt]; !seen {
			targets = append(targets, dt)
		}
		byTarget[dt] = append(byTarget[dt], doc)
	}
	f.prefetchDocTypeModules(ctx, refs)

	entities := make([]site.Entity, 0, len(targets))
	for _, dt := range targets {
		module := f.getDocTypeModule(ctx, dt)
		if !f.scope().has(module) {
			continue
		}
		entities = append(entities, site.Entity{
			Type:     def.Type,
			Name:     dt,
			Module:   module,
			Data:     map[string]any{"doctype": dt, def.RowsKey: byTarget[dt]},
			FilePath: export.FilePath(def.Type, dt, module),
		})
	}
	return entities, nil
}
