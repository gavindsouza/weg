/*
Copyright © 2025 Gavin <me@gavv.in>

What a pull removes from the committed export. A list fetch can come back
short (a page boundary shifting under an edit, a list narrowed by the API
user's permissions, a document it could not read), so nothing is removed on
the fetch's word: each record is asked for by name.
*/

package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// probeWorkers bounds the GetDoc requests a plan has in flight.
const probeWorkers = 8

// RecordProbe is what the site says about one record right now (GetDoc).
type RecordProbe struct {
	Doc  map[string]any // the record, when the site returned it
	Gone bool           // the site answered 404: it does not have the record
	// Err is any other answer (403, 429, 5xx, a timeout, a body that does
	// not parse): the site's state is unknown.
	Err error
}

type recordKey struct{ doctype, name string }

// siteCheck asks the site for records by name, once each.
type siteCheck struct {
	client *site.Client
	mu     sync.Mutex
	probes map[recordKey]RecordProbe
}

func (c *siteCheck) ask(ctx context.Context, k recordKey) RecordProbe {
	doc, err := c.client.GetDoc(ctx, k.doctype, k.name)
	switch {
	case err == nil && doc != nil:
		return RecordProbe{Doc: doc}
	case err == nil:
		return RecordProbe{Err: errors.New("the site answered without the record")}
	case site.IsNotFound(err):
		return RecordProbe{Gone: true}
	}
	return RecordProbe{Err: err}
}

// prefetch asks for every record in keys not asked yet, a few at a time.
func (c *siteCheck) prefetch(ctx context.Context, keys []recordKey) {
	var todo []recordKey
	seen := make(map[recordKey]bool)
	for _, k := range keys {
		if _, done := c.probes[k]; !done && !seen[k] {
			seen[k] = true
			todo = append(todo, k)
		}
	}
	work := make(chan recordKey)
	var wg sync.WaitGroup
	for i := 0; i < min(probeWorkers, len(todo)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range work {
				p := c.ask(ctx, k)
				c.mu.Lock()
				c.probes[k] = p
				c.mu.Unlock()
			}
		}()
	}
	for _, k := range todo {
		work <- k
	}
	close(work)
	wg.Wait()
}

func (c *siteCheck) get(ctx context.Context, doctype, name string) RecordProbe {
	k := recordKey{doctype, name}
	c.mu.Lock()
	p, ok := c.probes[k]
	c.mu.Unlock()
	if !ok {
		p = c.ask(ctx, k)
		c.mu.Lock()
		c.probes[k] = p
		c.mu.Unlock()
	}
	return p
}

// placement returns the path the fetch would export a record at, from the
// site's own copy of it: its module, or the module of the DocType it
// belongs to, read with GetDoc. A record whose module cannot be read is an
// error, never the fetch's catch-all module "_", which says nothing about
// where the record belongs.
func (c *siteCheck) placement(
	ctx context.Context, et site.EntityType, name string, doc map[string]any,
) (string, error) {
	module, ref, err := placementSource(et, name, doc)
	if err != nil {
		return "", err
	}
	if ref != "" {
		p := c.get(ctx, "DocType", ref)
		switch {
		case p.Err != nil:
			return "", fmt.Errorf("could not read DocType %q (%w)", ref, p.Err)
		case p.Gone:
			return "", fmt.Errorf("the site has no DocType %q", ref)
		}
		module = getString(p.Doc, "module")
	}
	if module == "" || export.Segment(module) == "_" {
		return "", errors.New("the site gives it no module")
	}
	return export.FilePath(et, name, module), nil
}

// placementSource says where a record's module comes from: the record's own
// module, or ref, the DocType whose module it takes.
func placementSource(et site.EntityType, name string, doc map[string]any) (module, ref string, err error) {
	switch et {
	case site.EntityDocType:
		return getString(doc, "module"), "", nil
	case site.EntityServerScript:
		if getString(doc, "script_type") == "DocType Event" {
			return "", getString(doc, "reference_doctype"), nil
		}
		return getString(doc, "module"), "", nil
	case site.EntityClientScript:
		return "", getString(doc, "dt"), nil
	case site.EntityReport:
		return "", getString(doc, "ref_doctype"), nil
	case site.EntityPrintFormat:
		return "", getString(doc, "doc_type"), nil
	case site.EntityWorkflow, site.EntityNotification:
		return "", getString(doc, "document_type"), nil
	case site.EntityLetterHead:
		return "Custom", "", nil
	case site.EntityCustomField, site.EntityPropertySetter:
		return "", name, nil
	case site.EntityWorkspace, site.EntityWebTemplate, site.EntityNumberCard,
		site.EntityDashboard, site.EntityDashboardChart:
		return "", "", fmt.Errorf("no export layout for %s", et)
	default:
		return "", "", fmt.Errorf("no export layout for %s", et)
	}
}

// Removal is a committed export file the site confirmed should go, and why.
type Removal struct {
	Path   string
	Reason string
}

// StaleEvidence is what a pull knows besides the site's answers.
type StaleEvidence struct {
	// Committed is the committed export (path -> content).
	Committed map[string][]byte
	// Local marks the files with local work not yet pushed: they stay.
	Local map[string]bool
	// HasBaseline reports a push baseline (.weg/last_push_commit), which
	// tells local work apart: a committed file outside Local holds what the
	// site had. Without one (a CI checkout), a file the site has no record
	// of may be a document made locally and not pushed yet.
	HasBaseline bool
	// Hold, when set, keeps every file, for this reason.
	Hold string
	// Deletions are the site's Deleted Document rows inside the pull's
	// window (FetchDeletions).
	Deletions []site.VersionRecord
}

// StalePlan is what a pull does with the committed records the fetch does
// not reproduce.
type StalePlan struct {
	// Removals are the files to remove, sorted by path.
	Removals []Removal
	// Deletions are the window's deletions the replay may apply.
	Deletions []site.VersionRecord
	// Kept says, per file or row, why something the fetch did not produce
	// stays.
	Kept []string
	// Skipped says, per deletion left out of Deletions, why.
	Skipped []string
}

// PlanStale asks the site, record by record, about every committed export
// record the fetch does not reproduce, and plans what goes. A committed
// file (or a Custom Field / Property Setter row of one) goes only when the
// site confirms it right now:
//
//   - GetDoc on the record answers 404, and the file held what the site
//     had: the site recorded the record's deletion inside the pull's window
//     (that Deleted Document row's replay removes it, credited to who
//     deleted it), or a push baseline shows the file has no local work
//     (then it goes in the reconcile commit). A Deleted Document row from
//     before the window is not evidence: the file may have been brought
//     back since.
//   - The fetch exports the record at another path, and the site's copy
//     places it exactly there (a module move).
//   - The site returns the record and would not export it (a DocType that
//     is no longer custom, a Report or Print Format made standard, a
//     system-generated Custom Field).
//
// Anything else keeps the file, with a line in Kept: an error from the
// site, a record it still has and would export, a move it does not
// confirm. Rows the site still has (or cannot be asked about) are merged
// back into their DocType's fetched file in result, so a short list loses
// none. Files with local work stay, nothing goes when a DocType's module
// could not be read, files of an entity type whose fetch was incomplete
// stay, and files of a module marked sync = false go only on a deletion
// recorded in the window.
//
// The window's deletions are checked the same way: one of a record the
// fetch does not export now is replayed only when GetDoc confirms the
// record is gone, so a record restored or created again since, which the
// fetch missed, is never removed.
func (f *Fetcher) PlanStale(ctx context.Context, result *site.FetchResult, ev StaleEvidence) *StalePlan {
	p := &stalePlanner{
		plan:     &StalePlan{},
		check:    &siteCheck{client: f.Client, probes: make(map[recordKey]RecordProbe)},
		cfg:      f.Config,
		result:   result,
		ev:       ev,
		fetched:  indexFetch(result),
		unsynced: unsyncedModules(f.Config),
		inWindow: make(map[string]site.VersionRecord),
	}
	p.collectCommitted()
	p.check.prefetch(ctx, p.keys)
	for _, d := range ev.Deletions {
		p.gateDeletion(d)
	}
	for _, d := range p.docs {
		p.planDoc(ctx, d)
	}
	for _, rf := range p.files {
		p.planRows(ctx, rf)
	}
	sort.SliceStable(p.plan.Removals, func(i, j int) bool { return p.plan.Removals[i].Path < p.plan.Removals[j].Path })
	return p.plan
}

// Reasons a file stays that several rules give.
const (
	noBaseline = "without a push baseline (.weg/last_push_commit) the file may be local work not pushed yet; " +
		"remove it by hand if the record was deleted"
	unsyncedGone = "its module is marked sync = false, " +
		"where only a deletion recorded in this pull's window removes a file"
	lookupFailedHold = "the module of some DocTypes could not be read, " +
		"so files may have been placed away from their usual paths"
)

// fetchIndex is what the fetch exports now.
type fetchIndex struct {
	exportedAt map[string]string       // document unit -> path
	byPath     map[string]bool         // fetched paths
	rowsNow    map[string]bool         // fetched row units
	aggregated map[string]*site.Entity // Custom Field / Property Setter file unit -> entity
}

func indexFetch(result *site.FetchResult) fetchIndex {
	idx := fetchIndex{
		exportedAt: make(map[string]string),
		byPath:     make(map[string]bool),
		rowsNow:    make(map[string]bool),
		aggregated: make(map[string]*site.Entity),
	}
	for i := range result.Entities {
		e := &result.Entities[i]
		idx.byPath[e.FilePath] = true
		if rowsKey, agg := aggregatedRows[e.Type]; agg {
			idx.aggregated[entityKey(e.Type, e.Name)] = e
			for _, row := range rowList(e.Data[rowsKey]) {
				idx.rowsNow[entityKey(e.Type, getString(row, "name"))] = true
			}
			continue
		}
		idx.exportedAt[entityKey(e.Type, e.Name)] = e.FilePath
	}
	return idx
}

// unsyncedModules returns the path segments of the modules marked sync = false.
func unsyncedModules(cfg *site.SiteConfig) map[string]bool {
	unsynced := make(map[string]bool)
	for name, info := range cfg.Modules {
		if !info.Sync {
			unsynced[export.Segment(name)] = true
		}
	}
	return unsynced
}

// docFile is a committed document file the fetch does not reproduce.
type docFile struct {
	path string
	et   site.EntityType
	name string
}

// rowsFile is a committed Custom Field / Property Setter file the fetch does
// not reproduce, with the rows of it the fetch did not list.
type rowsFile struct {
	path    string
	et      site.EntityType
	target  string
	missing []map[string]any
}

// keptRows are the rows of a rowsFile that stay, each with why.
type keptRows struct {
	rows []any
	why  []string
}

// stalePlanner holds one PlanStale run.
type stalePlanner struct {
	plan     *StalePlan
	check    *siteCheck
	cfg      *site.SiteConfig
	result   *site.FetchResult
	ev       StaleEvidence
	fetched  fetchIndex
	unsynced map[string]bool
	// inWindow is the newest deletion in the window per record unit.
	inWindow map[string]site.VersionRecord

	// The committed records the fetch does not reproduce, and the records
	// to ask the site about.
	docs  []docFile
	files []rowsFile
	keys  []recordKey
}

// collectCommitted finds the committed records the fetch does not
// reproduce, in path order.
func (p *stalePlanner) collectCommitted() {
	paths := make([]string, 0, len(p.ev.Committed))
	for path := range p.ev.Committed {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		p.collectFile(path)
	}
}

func (p *stalePlanner) collectFile(path string) {
	if export.CheckExportPath(path) != nil {
		return
	}
	et, ok := entityTypeOfPath(path)
	if !ok || !p.cfg.Sync.Entities.Enabled(et) {
		return
	}
	var doc map[string]any
	if err := json.Unmarshal(p.ev.Committed[path], &doc); err != nil || doc == nil {
		if !p.fetched.byPath[path] {
			p.plan.keep(path, "cannot read which document it holds")
		}
		return
	}
	if rowsKey, agg := aggregatedRows[et]; agg {
		p.collectRowsFile(path, et, rowsKey, doc)
		return
	}
	p.collectDocFile(path, et, doc)
}

func (p *stalePlanner) collectDocFile(path string, et site.EntityType, doc map[string]any) {
	if p.fetched.byPath[path] {
		return
	}
	name := getString(doc, "name")
	if name == "" {
		p.plan.keep(path, "cannot tell which document it holds")
		return
	}
	p.docs = append(p.docs, docFile{path, et, name})
	p.keys = append(p.keys, recordKey{entityTypeDoctype(et), name})
}

func (p *stalePlanner) collectRowsFile(path string, et site.EntityType, rowsKey string, doc map[string]any) {
	target := getString(doc, "doctype")
	if target == "" {
		if !p.fetched.byPath[path] {
			p.plan.keep(path, "cannot tell which DocType its rows belong to")
		}
		return
	}
	e := p.fetched.aggregated[entityKey(et, target)]
	have := make(map[string]bool)
	if e != nil {
		for _, row := range rowList(e.Data[rowsKey]) {
			have[getString(row, "name")] = true
		}
	}
	var missing []map[string]any
	for _, row := range rowList(doc[rowsKey]) {
		if n := getString(row, "name"); n != "" && !have[n] {
			missing = append(missing, row)
			p.keys = append(p.keys, recordKey{entityTypeDoctype(et), n})
		}
	}
	if e != nil && e.FilePath == path && len(missing) == 0 {
		return
	}
	p.files = append(p.files, rowsFile{path, et, target, missing})
}

// gateDeletion records the newest deletion per record and decides whether
// the replay may apply d.
func (p *stalePlanner) gateDeletion(d site.VersionRecord) {
	et, ok := DoctypeToEntityType[d.RefDoctype]
	if !ok {
		p.plan.Deletions = append(p.plan.Deletions, d)
		return
	}
	unit := entityKey(et, d.Docname)
	if prev, seen := p.inWindow[unit]; !seen || lessVersion(prev, d) {
		p.inWindow[unit] = d
	}
	_, exported := p.fetched.exportedAt[unit]
	if exported || p.fetched.rowsNow[unit] {
		// Created again since: the replay removes it, then brings it back.
		p.plan.Deletions = append(p.plan.Deletions, d)
		return
	}
	probe, held := p.check.probes[recordKey{d.RefDoctype, d.Docname}]
	switch {
	case !held || probe.Gone:
		p.plan.Deletions = append(p.plan.Deletions, d)
	case probe.Err != nil:
		p.plan.Skipped = append(p.plan.Skipped, fmt.Sprintf(
			"%s %q (deleted by %s at %s): could not ask the site whether it still has it (%v)",
			d.RefDoctype, d.Docname, d.Owner, d.Creation, probe.Err))
	default:
		p.plan.Skipped = append(p.plan.Skipped, fmt.Sprintf("%s %q (deleted by %s at %s): the site has it again",
			d.RefDoctype, d.Docname, d.Owner, d.Creation))
	}
}

// deletedBy names who deleted the record unit inside the window, or is
// empty when the window recorded no deletion of it.
func (p *stalePlanner) deletedBy(unit string) string {
	d, ok := p.inWindow[unit]
	if !ok {
		return ""
	}
	return fmt.Sprintf("deleted by %s at %s", d.Owner, d.Creation)
}

// hold says why the file at path stays whatever the site answers, or is
// empty.
func (p *stalePlanner) hold(et site.EntityType, path string) string {
	switch {
	case p.ev.Hold != "":
		return p.ev.Hold
	case len(p.result.ModuleLookupFailed) > 0:
		return lookupFailedHold
	case len(p.result.Incomplete[et]) > 0:
		return fmt.Sprintf("the fetch could not read every %s", et)
	case p.ev.Local[path]:
		return "it has local changes not yet pushed"
	}
	return ""
}

// isUnsynced reports whether path lies in a module marked sync = false.
func (p *stalePlanner) isUnsynced(path string) bool {
	module, _, _ := strings.Cut(path, "/")
	return p.unsynced[module]
}

// planDoc decides whether a committed document file goes.
func (p *stalePlanner) planDoc(ctx context.Context, d docFile) {
	doctype := entityTypeDoctype(d.et)
	unit := entityKey(d.et, d.name)
	probe := p.check.get(ctx, doctype, d.name)
	held, off := p.hold(d.et, d.path), p.isUnsynced(d.path)
	switch {
	case probe.Gone && p.deletedBy(unit) != "":
		if held == "" {
			p.plan.remove(d.path, p.deletedBy(unit))
		}
	case held != "":
		p.plan.keep(d.path, held)
	case probe.Err != nil:
		p.plan.keep(d.path, fmt.Sprintf("could not ask the site for %s %q (%v)", doctype, d.name, probe.Err))
	case probe.Gone:
		p.planGoneDoc(d, doctype, off)
	case !exportable(d.et, probe.Doc):
		p.planUnexportedDoc(d, doctype, off)
	case p.fetched.exportedAt[unit] != "":
		p.planMovedDoc(ctx, d, doctype, probe.Doc, off)
	default:
		p.plan.keep(d.path, fmt.Sprintf(
			"the site still has %s %q and would export it, but the fetch did not list it", doctype, d.name))
	}
}

// planGoneDoc handles a document the site answered 404 for, with no
// deletion of it recorded in the window.
func (p *stalePlanner) planGoneDoc(d docFile, doctype string, off bool) {
	switch {
	case off:
		p.plan.keep(d.path, fmt.Sprintf("the site has no %s %q, but %s", doctype, d.name, unsyncedGone))
	case p.ev.HasBaseline:
		p.plan.remove(d.path, "deleted")
	default:
		p.plan.keep(d.path, fmt.Sprintf(
			"the site has no %s %q and recorded no deletion of it in this pull's window, and %s",
			doctype, d.name, noBaseline))
	}
}

// planUnexportedDoc handles a document the site has but would not export.
func (p *stalePlanner) planUnexportedDoc(d docFile, doctype string, off bool) {
	if off {
		p.plan.keep(d.path, fmt.Sprintf(
			"the site no longer exports %s %q, but its module is marked sync = false", doctype, d.name))
		return
	}
	p.plan.remove(d.path, "no longer exported (made standard)")
}

// planMovedDoc handles a document the fetch exports at another path: it goes
// only when the site's copy places it exactly there.
func (p *stalePlanner) planMovedDoc(ctx context.Context, d docFile, doctype string, doc map[string]any, off bool) {
	to := p.fetched.exportedAt[entityKey(d.et, d.name)]
	want, err := p.check.placement(ctx, d.et, d.name, doc)
	switch {
	case err != nil:
		p.plan.keep(d.path, fmt.Sprintf(
			"the fetch exports %s %q at %s, but its placement could not be confirmed: %v", doctype, d.name, to, err))
	case want != to:
		p.plan.keep(d.path, fmt.Sprintf(
			"the fetch exports %s %q at %s, but the site places it at %s", doctype, d.name, to, want))
	case off:
		p.plan.keep(d.path, fmt.Sprintf("%s %q moved to %s, but its old module is marked sync = false", doctype, d.name, to))
	default:
		p.plan.remove(d.path, "moved to "+to)
	}
}

// planRows decides what happens to a committed Custom Field / Property
// Setter file and the rows of it the fetch did not list.
func (p *stalePlanner) planRows(ctx context.Context, rf rowsFile) {
	held := p.hold(rf.et, rf.path)
	kept := p.keepRows(ctx, rf)
	e := p.fetched.aggregated[entityKey(rf.et, rf.target)]
	switch {
	case e != nil && e.FilePath == rf.path:
		mergeRows(e, aggregatedRows[rf.et], kept.rows)
		p.keepEach(rf.path, "kept a row: ", kept.why)
	case e != nil:
		p.planMovedRows(ctx, rf, e, kept, held)
	case held != "":
		p.plan.keep(rf.path, held)
	case len(kept.rows) > 0:
		p.keepEach(rf.path, "", kept.why)
	default:
		p.plan.remove(rf.path, fmt.Sprintf("the site no longer has its %s rows", entityTypeDoctype(rf.et)))
	}
}

// keepRows asks the site about each missing row of rf and returns the rows
// that stay.
func (p *stalePlanner) keepRows(ctx context.Context, rf rowsFile) keptRows {
	var kept keptRows
	off := p.isUnsynced(rf.path)
	for _, row := range rf.missing {
		if reason := p.rowKeepReason(ctx, rf, row, off); reason != "" {
			kept.rows = append(kept.rows, row)
			kept.why = append(kept.why, reason)
		}
	}
	return kept
}

// rowKeepReason says why a row the fetch did not list stays, or is empty
// when it goes.
func (p *stalePlanner) rowKeepReason(ctx context.Context, rf rowsFile, row map[string]any, off bool) string {
	doctype := entityTypeDoctype(rf.et)
	n := getString(row, "name")
	unit := entityKey(rf.et, n)
	probe := p.check.get(ctx, doctype, n)
	switch {
	case probe.Gone && p.deletedBy(unit) != "":
		return ""
	case probe.Err != nil:
		return fmt.Sprintf("could not ask the site for %s %q (%v)", doctype, n, probe.Err)
	case probe.Gone && off:
		return fmt.Sprintf("the site has no %s %q, but %s", doctype, n, unsyncedGone)
	case probe.Gone && p.ev.HasBaseline && !p.ev.Local[rf.path]:
		return ""
	case probe.Gone:
		return fmt.Sprintf("the site has no %s %q and recorded no deletion of it in this pull's window, and %s",
			doctype, n, noBaseline)
	case !exportableRow(rf.et, probe.Doc):
		if off {
			return fmt.Sprintf("the site no longer exports %s %q, but the module is marked sync = false", doctype, n)
		}
		return ""
	case rowTarget(rf.et, probe.Doc) != rf.target && p.fetched.rowsNow[unit]:
		// Exported in its own DocType's file now.
		return ""
	default:
		return fmt.Sprintf("the site still has %s %q and would export it, but the fetch did not list it", doctype, n)
	}
}

// planMovedRows handles a rows file whose rows the fetch exports in another
// file: it goes only when the site places them exactly there.
func (p *stalePlanner) planMovedRows(ctx context.Context, rf rowsFile, e *site.Entity, kept keptRows, held string) {
	doctype := entityTypeDoctype(rf.et)
	want, err := p.check.placement(ctx, rf.et, rf.target, nil)
	switch {
	case err != nil:
		p.plan.keep(rf.path, fmt.Sprintf(
			"the fetch exports the %s rows of %s at %s, but their placement could not be confirmed: %v",
			doctype, rf.target, e.FilePath, err))
	case want != e.FilePath:
		p.plan.keep(rf.path, fmt.Sprintf(
			"the fetch exports the %s rows of %s at %s, but the site places them at %s",
			doctype, rf.target, e.FilePath, want))
	case held != "":
		p.plan.keep(rf.path, held)
	case p.isUnsynced(rf.path):
		p.plan.keep(rf.path, fmt.Sprintf(
			"the %s rows of %s moved to %s, but the old module is marked sync = false", doctype, rf.target, e.FilePath))
	default:
		mergeRows(e, aggregatedRows[rf.et], kept.rows)
		p.keepEach(e.FilePath, "kept a row: ", kept.why)
		p.plan.remove(rf.path, "moved to "+e.FilePath)
	}
}

// keepEach adds a Kept line for path per reason, each after prefix.
func (p *stalePlanner) keepEach(path, prefix string, why []string) {
	for _, w := range why {
		p.plan.keep(path, prefix+w)
	}
}

func (p *StalePlan) keep(path, why string) { p.Kept = append(p.Kept, path+": "+why) }

func (p *StalePlan) remove(path, why string) {
	p.Removals = append(p.Removals, Removal{Path: path, Reason: why})
}

// mergeRows adds rows to a fetched Custom Field / Property Setter file.
func mergeRows(e *site.Entity, rowsKey string, rows []any) {
	if len(rows) == 0 {
		return
	}
	e.Data[rowsKey] = append(anyRows(e.Data[rowsKey]), rows...)
}

// exportable reports whether the fetch would export doc, a document of
// type et the site has: false for a DocType that is no longer custom and a
// Report or Print Format that is now standard.
func exportable(et site.EntityType, doc map[string]any) bool {
	switch et {
	case site.EntityDocType:
		return truthy(doc["custom"])
	case site.EntityReport:
		return getString(doc, "is_standard") == "No"
	case site.EntityPrintFormat:
		return getString(doc, "standard") == "No"
	case site.EntityCustomField, site.EntityPropertySetter, site.EntityClientScript, site.EntityServerScript,
		site.EntityWorkflow, site.EntityNotification, site.EntityWorkspace, site.EntityLetterHead,
		site.EntityWebTemplate, site.EntityNumberCard, site.EntityDashboard, site.EntityDashboardChart:
		return true
	}
	return true
}

// exportableRow reports whether the fetch would export a Custom Field or
// Property Setter row the site has: false for a system-generated field.
func exportableRow(et site.EntityType, row map[string]any) bool {
	return et != site.EntityCustomField || !truthy(row["is_system_generated"])
}

// rowTarget is the DocType a Custom Field or Property Setter row belongs to.
func rowTarget(et site.EntityType, row map[string]any) string {
	if et == site.EntityPropertySetter {
		return getString(row, "doc_type")
	}
	return getString(row, "dt")
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != "" && x != "0"
	}
	return false
}
