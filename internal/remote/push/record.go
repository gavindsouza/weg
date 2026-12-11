/*
Copyright © 2025 Gavin <me@gavv.in>

The record of a push: what the site now holds of the documents the push
finished, committed to the site branch and merged into the user's branch.
*/

package push

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/history"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// finished is a change the push is done with: written, skipped because the
// site holds it, or a delete of a document the site no longer has. name is
// its name on the site, which the site gives a row created without one.
type finished struct {
	c     *Checked
	name  string
	label string // what the push did, for the record's message
}

// rowsKey names one per-DocType file of a type exported as rows.
type rowsKey struct {
	et     site.EntityType
	target string
}

// recording is the site branch commit a push builds, and what its merge
// takes from it into HEAD's branch, drops there and writes there.
type recording struct {
	commit     gitx.ReplayCommit
	take, drop []string
	writes     []gitx.FileWrite  // HEAD's copies of the rows files the push finished in part
	tipFiles   map[string][]byte // the site branch's files, read when a rows file needs them
	headFiles  map[string][]byte // HEAD's files, read when a rows file needs them
}

// record runs after the writes, whatever their outcome: it commits what
// the site now holds of every finished document to the site branch as one
// commit and merges that into HEAD's branch, taking the finished
// documents' files and nothing else, so a document that failed, was not
// sent or was declined keeps its local edit. It runs on even after an
// interrupt, so what reached the site is recorded. It sets the result's
// SiteTip.
func (w *writer) record(ctx context.Context) error {
	plan := w.p.Plan
	w.res.SiteTip = plan.Branch.Start
	if len(w.finished) == 0 {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	rec := &recording{commit: gitx.ReplayCommit{Label: "the pushed documents"}}
	if err := w.recordDocuments(ctx, rec); err != nil {
		return err
	}
	if err := w.recordRows(ctx, rec); err != nil {
		return err
	}
	var lines []string
	for _, f := range w.finished {
		lines = append(lines, fmt.Sprintf("%s %s %s", f.label, f.c.Doctype, f.name))
	}
	date := w.now().Format(time.RFC3339)
	rec.commit.Date = date
	rec.commit.Message = "Push to " + plan.Config.Site.URL + "\n\n" + strings.Join(lines, "\n") + "\n"
	tip, err := w.publish(ctx, rec.commit)
	if err != nil {
		return err
	}
	w.res.SiteTip = tip
	if tip == plan.Branch.Start {
		return nil
	}
	return w.mergeBack(ctx, rec, tip, date)
}

// recordDocuments adds the finished whole documents to rec: a deleted one
// removed with its sibling files, any other re-read from the site and
// written as a pull writes it.
func (w *writer) recordDocuments(ctx context.Context, rec *recording) error {
	for _, f := range w.finished {
		def, _ := site.Lookup(f.c.Type)
		if def.RowsKey != "" {
			continue
		}
		if f.c.Action == Delete {
			gone := withSiblings(f.c.Type, f.c.Path)
			rec.commit.Removed = append(rec.commit.Removed, gone...)
			rec.drop = append(rec.drop, gone...)
			continue
		}
		e, ok, err := w.p.Fetcher.FetchDocument(ctx, def, f.c.Name)
		if err != nil {
			return readBackFailed(f.c.Doctype, f.c.Name, err)
		}
		if !ok {
			w.r.warn("the site branch does not record %s %s: the site no longer has it inside the export's scope; "+
				"run weg remote pull", f.c.Doctype, f.c.Name)
			continue
		}
		if err = w.addEntity(ctx, rec, e, []string{tipPath(f.c.Change)}, []string{f.c.Path}, true); err != nil {
			return err
		}
	}
	return nil
}

// recordRows adds, for each per-DocType file a finished row belongs to,
// the site's file of that DocType to rec, as a pull builds it. A file
// holding a change the push did not finish records only the finished
// rows' new state over the site branch's file, and is not taken into
// HEAD's branch: HEAD's copy gets the finished rows' new state instead,
// so a row created without a name gets the site's, and its other rows
// keep their local edits there; site changes to them wait for the next
// pull.
func (w *writer) recordRows(ctx context.Context, rec *recording) error {
	keys, names := w.finishedRows()
	for _, k := range keys {
		if err := w.recordRowsFile(ctx, rec, k, names[k]); err != nil {
			return err
		}
	}
	return nil
}

// finishedRows returns the per-DocType files of the finished rows, in the
// order the push finished them, and the names of each file's finished
// rows.
func (w *writer) finishedRows() ([]rowsKey, map[rowsKey]map[string]bool) {
	names := map[rowsKey]map[string]bool{}
	var keys []rowsKey
	for _, f := range w.finished {
		def, _ := site.Lookup(f.c.Type)
		for _, k := range targetsOf(def, f.c.Change) {
			if names[k] == nil {
				names[k] = map[string]bool{}
				keys = append(keys, k)
			}
			names[k][f.name] = true
		}
	}
	return keys, names
}

// recordRowsFile adds the per-DocType file k, whose finished rows are
// names, to rec.
func (w *writer) recordRowsFile(ctx context.Context, rec *recording, k rowsKey, names map[string]bool) error {
	def, _ := site.Lookup(k.et)
	tipPaths, headPaths, complete := w.rowsFiles(def, k)
	e, err := w.p.Fetcher.FetchRowsOf(ctx, def, k.target)
	if err != nil {
		return readBackFailed(def.Doctype, "rows of "+k.target, err)
	}
	if !complete {
		if err = w.patchHeadRows(ctx, rec, def, k, rowsOf(e.Data[def.RowsKey])); err != nil {
			return err
		}
		at := slices.Concat(tipPaths, headPaths, []string{e.FilePath})
		if e, err = w.patchRows(ctx, rec, def, e, at, names); err != nil {
			return err
		}
	}
	return w.addEntity(ctx, rec, e, tipPaths, headPaths, complete)
}

// patchHeadRows adds to rec's writes HEAD's copy of the per-DocType file
// k with each row the push created or updated there replaced by the
// site's copy among siteRows. The file's other rows are left as HEAD has
// them.
func (w *writer) patchHeadRows(
	ctx context.Context, rec *recording, def site.EntityDef, k rowsKey, siteRows []map[string]any,
) error {
	var done []finished
	for _, f := range w.finished {
		if f.c.Type == k.et && f.c.Action != Delete && f.c.Local[def.RowTarget] == k.target {
			done = append(done, f)
		}
	}
	if len(done) == 0 {
		return nil
	}
	if rec.headFiles == nil {
		files, err := export.ReadCommittedFilesAt(ctx, w.git, w.p.Plan.Dir, w.p.Plan.Head)
		if err != nil {
			return err
		}
		rec.headFiles = files
	}
	path := done[0].c.Path
	doc, err := export.Assemble(def.Type, path, export.FilesReader(rec.headFiles))
	if err != nil {
		return fmt.Errorf("failed to record %s: %w", path, err)
	}
	rows, _ := rowMaps(doc[def.RowsKey])
	doc[def.RowsKey] = withSiteRows(def.Type, rows, done, siteRows)
	written, _, err := export.EntityFiles(def.Type, path, doc, w.secretsOf(ctx, def))
	if err != nil {
		return fmt.Errorf("failed to record %s: %w", path, err)
	}
	rec.writes = append(rec.writes, written...)
	return nil
}

// withSiteRows returns rows with each row of a finished change in done
// replaced by the site's copy among siteRows. A created row is found by
// its content, as it has no name at HEAD.
func withSiteRows(
	et site.EntityType, rows []map[string]any, done []finished, siteRows []map[string]any,
) []map[string]any {
	bySite := map[string]map[string]any{}
	for _, row := range siteRows {
		bySite[rowName(row)] = row
	}
	done = slices.Clone(done)
	for i, row := range rows {
		name := rowName(row)
		j := slices.IndexFunc(done, func(f finished) bool {
			return f.c.Name == name && (name != "" || equal(et, f.c.Local, row))
		})
		if j < 0 {
			continue
		}
		if now, onSite := bySite[done[j].name]; onSite {
			rows[i] = now
		}
		done = slices.Delete(done, j, j+1)
	}
	return rows
}

// rowsFiles returns the files the DocType k's rows are at on the site
// branch and at HEAD, and whether the push finished every change to them.
func (w *writer) rowsFiles(def site.EntityDef, k rowsKey) (tipPaths, headPaths []string, complete bool) {
	complete = true
	for i := range w.p.Changes {
		c := &w.p.Changes[i]
		if c.Type != k.et || !slices.Contains(targetsOf(def, c.Change), k) {
			continue
		}
		if c.Action != Create {
			tipPaths = append(tipPaths, tipPath(c.Change))
		}
		if c.Action != Delete {
			headPaths = append(headPaths, c.Path)
		}
		complete = complete && slices.ContainsFunc(w.finished, func(f finished) bool { return f.c == c })
	}
	return tipPaths, headPaths, complete
}

// patchRows returns e with the rows of the site branch's file of its
// DocType, the first of paths it has, each finished row replaced by the
// site's copy, dropped when the site has none, and the finished rows the
// file lacked added.
func (w *writer) patchRows(
	ctx context.Context, rec *recording, def site.EntityDef, e site.Entity, paths []string, finished map[string]bool,
) (site.Entity, error) {
	if rec.tipFiles == nil {
		files, err := export.ReadCommittedFilesAt(ctx, w.git, w.p.Plan.Dir, w.p.Plan.Branch.Start)
		if err != nil {
			return e, err
		}
		rec.tipFiles = files
	}
	var tipRows []map[string]any
	for _, p := range paths {
		if doc, err := export.Assemble(def.Type, p, export.FilesReader(rec.tipFiles)); err == nil {
			tipRows, _ = rowMaps(doc[def.RowsKey])
			break
		}
	}
	siteRows := rowsOf(e.Data[def.RowsKey])
	bySite := map[string]map[string]any{}
	for _, row := range siteRows {
		bySite[rowName(row)] = row
	}
	var rows []map[string]any
	held := map[string]bool{}
	for _, row := range tipRows {
		name := rowName(row)
		held[name] = true
		switch now, onSite := bySite[name]; {
		case !finished[name]:
			rows = append(rows, row)
		case onSite:
			rows = append(rows, now)
		}
	}
	for _, row := range siteRows {
		if name := rowName(row); finished[name] && !held[name] {
			rows = append(rows, row)
		}
	}
	e.Data = map[string]any{"doctype": e.Name, def.RowsKey: rows}
	return e, nil
}

// addEntity adds the site's copy e of a document to rec: its files
// written, its sibling files the site left empty removed, and its files
// at tipPaths removed where the site files it elsewhere. A rows file
// without rows is removed instead. With take, the merge takes its files
// into HEAD's branch and drops what the commit removed and its files at
// headPaths where the site files it elsewhere.
func (w *writer) addEntity(
	ctx context.Context, rec *recording, e site.Entity, tipPaths, headPaths []string, take bool,
) error {
	if !history.InScope(w.p.Plan.Config, e.FilePath) {
		w.r.warn("the site branch does not record %s %s: the site files it outside the export's scope; "+
			"run weg remote pull", e.Type, e.Name)
		return nil
	}
	written, removed, err := w.entityFiles(ctx, e)
	if err != nil {
		return err
	}
	removed = append(removed, elsewhere(e.Type, tipPaths, e.FilePath)...)
	rec.commit.Writes = append(rec.commit.Writes, written...)
	rec.commit.Removed = append(rec.commit.Removed, removed...)
	if !take {
		return nil
	}
	for _, f := range written {
		rec.take = append(rec.take, f.Path)
	}
	rec.drop = append(append(rec.drop, removed...), elsewhere(e.Type, headPaths, e.FilePath)...)
	return nil
}

// entityFiles returns the files the site's copy e of a document is
// exported as and the sibling files it leaves empty, as a pull writes
// them; for a rows file without rows, no files and the file itself.
func (w *writer) entityFiles(ctx context.Context, e site.Entity) ([]gitx.FileWrite, []string, error) {
	if err := export.CheckExportPath(e.FilePath); err != nil {
		return nil, nil, fmt.Errorf("failed to record %s: %w", e.Name, err)
	}
	def, _ := site.Lookup(e.Type)
	if def.RowsKey != "" && len(rowsOf(e.Data[def.RowsKey])) == 0 {
		return nil, []string{e.FilePath}, nil
	}
	written, empty, err := export.EntityFiles(e.Type, e.FilePath, e.Data, w.secretsOf(ctx, def))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to record %s: %w", e.Name, err)
	}
	return written, empty, nil
}

// elsewhere returns the files, sibling files included, of a document of
// type et at each of paths that is not at.
func elsewhere(et site.EntityType, paths []string, at string) []string {
	var out []string
	for _, p := range paths {
		if p != "" && p != at {
			out = append(out, withSiblings(et, p)...)
		}
	}
	return out
}

// publish commits c onto the site branch and moves the branch there, only
// if it is still where the push started. It returns the branch's new tip.
func (w *writer) publish(ctx context.Context, c gitx.ReplayCommit) (string, error) {
	ref := w.p.Plan.Branch
	fi := w.git.FastImportRef(w.p.Plan.Dir, ref.Ref, ref.Start, ref.Exists)
	if _, err := fi.Commit(ctx, c); err != nil {
		return "", errors.Join(recordFailed(err), fi.Discard(ctx))
	}
	tip, err := fi.End(ctx)
	if err != nil {
		return "", recordFailed(err)
	}
	if err = fi.Publish(ctx); err != nil {
		return "", errs.Failure(errs.CodeGit,
			"the site has the pushed documents but the site branch moved during the push; run weg remote pull", err)
	}
	return tip, nil
}

// mergeBack merges the site branch's new tip into HEAD's branch, taking
// rec's take, dropping its drop and writing its writes. The plan refused staged changes and
// uncommitted changes to the pushed documents' files; a file the site
// now files elsewhere is checked here.
func (w *writer) mergeBack(ctx context.Context, rec *recording, tip, date string) error {
	plan := w.p.Plan
	take := sortedSet(rec.take)
	written := make([]string, 0, len(rec.writes))
	for _, f := range rec.writes {
		written = append(written, f.Path)
	}
	drop := slices.DeleteFunc(sortedSet(rec.drop), func(p string) bool {
		return slices.Contains(take, p) || slices.Contains(written, p)
	})
	failed := func(err error) error {
		return errs.Failure(errs.CodeGit, fmt.Sprintf(
			"the site and %s hold the pushed documents, but merging the branch into yours failed; run git merge %s",
			plan.Branch.Branch, plan.Branch.Branch), err)
	}
	dirty, err := w.git.DirtyPaths(ctx, plan.Dir, slices.Concat(take, drop, written))
	if err != nil {
		return failed(err)
	}
	if len(dirty) > 0 {
		return failed(fmt.Errorf("uncommitted changes to %s", named(dirty)))
	}
	msg := fmt.Sprintf("Merge %s after pushing to %s", plan.Branch.Branch, plan.Config.Site.URL)
	if err = w.git.RecordMerge(ctx, plan.Dir, tip, date, msg, take, drop, rec.writes); err != nil {
		return failed(err)
	}
	return nil
}

// recordFailed is the error of a site branch commit that could not be
// made.
func recordFailed(err error) error {
	return errs.Failure(errs.CodeGit,
		"the site has the pushed documents but recording them on the site branch failed; run weg remote pull", err)
}

// readBackFailed is the error of a pushed document the site would not
// serve back.
func readBackFailed(doctype, name string, err error) error {
	return fmt.Errorf("the site has the pushed documents but reading back %s %s failed, so the site branch "+
		"did not move; run weg remote pull: %w", doctype, name, site.Classify("read back "+doctype+" "+name, err))
}

// targetsOf returns the per-DocType files a change of a rows type touches:
// its row's DocType at HEAD and on the site branch.
func targetsOf(def site.EntityDef, c Change) []rowsKey {
	var out []rowsKey
	for _, doc := range []map[string]any{c.Local, c.Base} {
		if target, _ := doc[def.RowTarget].(string); target != "" && !slices.Contains(out, rowsKey{c.Type, target}) {
			out = append(out, rowsKey{c.Type, target})
		}
	}
	return out
}

// tipPath is the file c's document is at on the site branch; "" for a
// create.
func tipPath(c Change) string {
	switch {
	case c.Action == Create:
		return ""
	case c.BasePath != "":
		return c.BasePath
	}
	return c.Path
}

// withSiblings is the JSON file p of a document of type et and its
// sibling files.
func withSiblings(et site.EntityType, p string) []string {
	return append([]string{p}, export.SiblingPaths(et, p)...)
}

// rowsOf returns the rows of a rows file's rows key, as a fetch or a
// read of the file holds them.
func rowsOf(v any) []map[string]any {
	if rows, ok := v.([]map[string]any); ok {
		return rows
	}
	rows, _ := rowMaps(v)
	return rows
}

// rowName is a row's name.
func rowName(row map[string]any) string {
	name, _ := row["name"].(string)
	return name
}

// sortedSet returns paths sorted, without duplicates or empty entries.
func sortedSet(paths []string) []string {
	out := slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return p == "" })
	slices.Sort(out)
	return slices.Compact(out)
}
