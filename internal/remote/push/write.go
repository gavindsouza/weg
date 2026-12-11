/*
Copyright © 2025 Gavin <me@gavv.in>

The push writes: each change the preflight passed, in link order, until
the first one the site refuses.
*/

package push

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// Push sends the export at or above opts.Dir to its site. It runs the
// preflight, which refuses before anything is written; a dry run then
// returns what the push would do. Otherwise it writes each change in
// order (ordered) and stops at the first the site refuses, so no document
// is written without the ones it links to: a TimestampMismatchError is a
// conflict, refused with exit 3, and any other failure ends the push with
// push_incomplete, exit 1. Either way the Result says what was written,
// what failed and what was not sent, and comes back with the error. After
// the writes, whatever their outcome, the site branch records what the
// site now holds of the documents the push finished and is merged into
// HEAD's branch (record); a failure to record comes back as the error when
// the writes succeeded, and as a warning when they did not.
func Push(ctx context.Context, opts Options) (*Result, error) {
	p, err := Preflight(ctx, opts)
	if err != nil {
		return nil, err
	}
	if opts.DryRun {
		return DryRunResult(p), nil
	}
	w := &writer{
		p: p, r: newReporter(opts.Events), git: gitx.New(opts.Runner), now: opts.Now,
		secrets: make(map[site.EntityType]site.Secrets),
	}
	if w.now == nil {
		w.now = time.Now
	}
	res, err := w.run(ctx)
	if recordErr := w.record(ctx); recordErr != nil {
		if err == nil {
			return res, recordErr
		}
		w.r.warn("%v", recordErr)
	}
	return res, err
}

// writer is one push's writes in progress.
type writer struct {
	p       *Prepared
	r       reporter
	git     gitx.Git
	now     func() time.Time
	res     *Result
	secrets map[site.EntityType]site.Secrets
	// finished are the changes the push is done with, in order.
	finished []finished
}

// run writes the prepared changes in order and returns the result.
func (w *writer) run(ctx context.Context) (*Result, error) {
	plan := w.p.Plan
	w.res = &Result{Site: plan.Config.Site.URL, SiteBranch: plan.Branch.Branch, Excluded: plan.Excluded}
	for _, c := range w.p.Changes {
		if c.Declined {
			w.res.Declined = append(w.res.Declined, itemOf(c.Change))
		}
	}
	order := ordered(w.p)
	if len(order) == 0 {
		return w.res, nil
	}
	w.r.step("Pushing %s to %s...", count(len(order), "document"), plan.Config.Site.URL)
	for i, c := range order {
		if err := w.write(ctx, c); err != nil {
			return w.res, w.stop(ctx, order, i, err)
		}
	}
	return w.res, nil
}

// write sends one change, or skips it when the site already holds it.
func (w *writer) write(ctx context.Context, c *Checked) error {
	def, _ := site.Lookup(c.Type)
	switch {
	case c.Action == Delete && c.AlreadyGone:
		w.skip(c, "the site no longer has it")
		return nil
	case c.Action != Delete && c.Site != nil && w.holds(ctx, def, c):
		w.skip(c, "the site already holds it")
		return nil
	}
	client := w.p.Client
	var body, saved map[string]any
	var err error
	switch c.Action {
	case Create:
		body = outgoing(def, c.Change, nil, w.secretsOf(ctx, def))
		saved, err = client.InsertDoc(ctx, c.Doctype, body)
	case Update:
		body = outgoing(def, c.Change, c.Site, w.secretsOf(ctx, def))
		saved, err = client.UpdateDoc(ctx, c.Doctype, c.Name, body, c.SendModified)
	case Delete:
		err = client.DeleteDoc(ctx, c.Doctype, c.Name)
	}
	if err != nil {
		return err
	}
	it := itemOf(c.Change)
	if name, _ := saved["name"].(string); it.Name == "" && name != "" {
		it.Name = name
	}
	w.res.Written = append(w.res.Written, it)
	w.finished = append(w.finished, finished{c: c, name: it.Name, label: pastTense[it.Action]})
	w.r.note("%s %s %s", pastTense[it.Action], it.Doctype, displayName(it))
	w.checkRunAs(def, it, body, saved)
	return nil
}

// skip records c as needing no write.
func (w *writer) skip(c *Checked, why string) {
	w.res.Skipped = append(w.res.Skipped, itemOf(c.Change))
	w.finished = append(w.finished, finished{c: c, name: c.Name, label: "skipped"})
	w.r.note("skipped %s %s: %s", c.Doctype, displayName(itemOf(c.Change)), why)
}

// holds reports whether the site's copy of c's document, as an export
// would hold it, is c's Local: then the write is not needed.
func (w *writer) holds(ctx context.Context, def site.EntityDef, c *Checked) bool {
	doc, ok := exportedCopy(def, c.Path, c.Site, w.secretsOf(ctx, def))
	return ok && equal(c.Type, doc, c.Local)
}

// exportedCopy returns siteDoc as an export at p would hold it: written as
// its files and assembled back from them. For a type exported as rows,
// siteDoc is one row and so is the copy.
func exportedCopy(def site.EntityDef, p string, siteDoc map[string]any, secrets site.Secrets) (map[string]any, bool) {
	data := siteDoc
	if def.RowsKey != "" {
		data = map[string]any{def.RowsKey: []any{siteDoc}}
	}
	files, _, err := export.EntityFiles(def.Type, p, data, secrets)
	if err != nil {
		return nil, false
	}
	byPath := make(map[string][]byte, len(files))
	for _, f := range files {
		byPath[f.Path] = f.Data
	}
	doc, err := export.Assemble(def.Type, p, export.FilesReader(byPath))
	if err != nil {
		return nil, false
	}
	if def.RowsKey == "" {
		return doc, true
	}
	rows, _ := rowMaps(doc[def.RowsKey])
	if len(rows) != 1 {
		return nil, false
	}
	return rows[0], true
}

// secretsOf returns the Password fields of def's documents by the site's
// live meta, read once per type. Without the meta only the registry's
// drops apply, and the push says so.
func (w *writer) secretsOf(ctx context.Context, def site.EntityDef) site.Secrets {
	if s, ok := w.secrets[def.Type]; ok {
		return s
	}
	s := w.p.Fetcher.Secrets(ctx, def)
	if s == nil {
		w.r.warn("could not read the site's meta of %s, so only the fields the export never holds "+
			"are left out of its documents, not its Password fields", def.Doctype)
	}
	w.secrets[def.Type] = s
	return s
}

// checkRunAs reports a Flow Trigger the site saved with another run_as
// than the one sent, as Frappe does for a key without System Manager
// (ADR 0013).
func (w *writer) checkRunAs(def site.EntityDef, it Item, body, saved map[string]any) {
	sent, _ := body["run_as"].(string)
	if def.Type != site.EntityFlowTrigger || sent == "" || saved == nil {
		return
	}
	got, _ := saved["run_as"].(string)
	if got == sent {
		return
	}
	w.res.Rewritten = append(w.res.Rewritten, Rewrite{
		Doctype: it.Doctype, Name: it.Name, Field: "run_as", Sent: sent, Got: got,
	})
	w.r.warn("the site saved %s %s with run_as %q, not the %q sent: the API key lacks System Manager",
		it.Doctype, it.Name, got, sent)
}

// stop records the change at order[i] as failed with err and the ones
// after it as not sent, and returns the push's error: a conflict for a
// TimestampMismatchError, the interrupt for a cancelled push, and
// push_incomplete for anything else. It never retries.
func (w *writer) stop(ctx context.Context, order []*Checked, i int, err error) error {
	c := order[i]
	failed := itemOf(c.Change)
	failed.Error = site.ServerMessage(err)
	for _, rest := range order[i+1:] {
		w.res.Unsent = append(w.res.Unsent, itemOf(rest.Change))
	}
	unsent := len(order) - i - 1
	switch {
	case ctx.Err() != nil || errors.Is(err, context.Canceled):
		failed.Code, failed.Error = errs.CodeInterrupted, "interrupted before the site answered"
		w.res.Failed = append(w.res.Failed, failed)
		cause := err
		if ctx.Err() != nil {
			cause = ctx.Err()
		}
		return fmt.Errorf("push interrupted after %d of %d documents: %w", i, len(order), cause)
	case site.IsTimestampMismatch(err):
		failed.Code = errs.CodeSiteChanged
		w.res.Failed = append(w.res.Failed, failed)
		return errs.Refused(errs.CodeSiteChanged, fmt.Sprintf(
			"%s %s changed on the site during the push, so it was not written; pushed %d of %d documents "+
				"and %s not sent", c.Doctype, c.Name, i, len(order), wereNot(unsent))).
			WithHint("weg remote pull, then push again")
	}
	if e, ok := errors.AsType[*errs.Error](site.Classify("write", err)); ok {
		failed.Code = e.Code
	}
	w.res.Failed = append(w.res.Failed, failed)
	return errs.Failure(errs.CodePushIncomplete, fmt.Sprintf(
		"pushed %d of %d documents; %s %s failed and %s not sent",
		i, len(order), c.Doctype, displayName(failed), wereNot(unsent)), nil).
		WithHint("fix what the site refused, commit, and push again: the documents not written are still local edits")
}

// wereNot is "<n> was" or "<n> were", for "... not sent".
func wereNot(n int) string {
	if n == 1 {
		return "1 was"
	}
	return fmt.Sprintf("%d were", n)
}
