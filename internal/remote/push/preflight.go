/*
Copyright © 2025 Gavin <me@gavv.in>

The push preflight: everything a push asks the site before it writes, so
that a refusal leaves the site as it was.
*/

package push

import (
	"context"
	"fmt"
	"slices"

	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/history"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// Checked is one change of the plan as the preflight found the site.
type Checked struct {
	Change
	// Site is the site's copy of the document; nil when it has none.
	Site map[string]any
	// SendModified is the modified an update sends: the site branch's, or
	// with --force the site's current one.
	SendModified string
	// AlreadyGone says the site no longer has the document a delete
	// removes: nothing is sent and the removal is still recorded.
	AlreadyGone bool
	// Declined says the person declined a deletion the change makes, so
	// the whole change is held back.
	Declined bool
}

// DocKey names a document on the site.
type DocKey struct{ Doctype, Name string }

// Prepared is a push the preflight passed: the plan, the site it goes to
// and each change as the site holds it.
type Prepared struct {
	Plan *Plan
	// Client and Fetcher talk to the site; nil when there is nothing to
	// push.
	Client  *site.Client
	Fetcher *history.Fetcher
	Changes []Checked
	// Links names, per pushed document of a type whose links a push
	// checks, the pushed documents it links to, which are written first.
	Links map[DocKey][]DocKey
}

// Preflight plans a push of the export at or above opts.Dir and checks it
// against the site before anything is written. It refuses, with exit 3, a
// push the export stops (Plan.Check), one to a site without a pushed
// type's DocType, one whose documents changed on the site since the site
// branch's tip (unless opts.Force, for edits), one that links a document
// the site lacks and this push does not create, and one whose deletions
// nobody authorized. A push with nothing to send asks the site nothing.
// Unless opts.DryRun, an export made before the site branch is migrated
// onto one once the export's own checks pass (migrate).
func Preflight(ctx context.Context, opts Options) (*Prepared, error) {
	plan, err := Load(ctx, LoadOptions{Dir: opts.Dir, Runner: opts.Runner})
	if err != nil {
		return nil, err
	}
	if err = plan.Check(); err != nil {
		return nil, err
	}
	r := newReporter(opts.Events)
	if !opts.DryRun {
		if err = migrate(ctx, gitx.New(opts.Runner), plan, r); err != nil {
			return nil, err
		}
	}
	p := &Prepared{Plan: plan}
	for _, c := range plan.Changes {
		p.Changes = append(p.Changes, Checked{Change: c})
	}
	if len(p.Changes) == 0 {
		return p, nil
	}
	pf := &preflight{opts: opts, r: r, p: p}
	for _, step := range []func(context.Context) error{
		pf.connect, pf.checkPresence, pf.readSite, pf.checkLinks, pf.authorizeDeletions,
	} {
		if err = step(ctx); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// migrate moves an export made before the site branch onto one, once and
// before the site is asked anything: it creates the branch at the push
// baseline file's commit the plan starts from, and removes the file, so
// even a push that writes nothing leaves the branch as the one record of
// what the site holds. A file Open could not use was refused before this.
func migrate(ctx context.Context, git gitx.Git, plan *Plan, r reporter) error {
	if !plan.Branch.FromFile {
		return nil
	}
	if err := git.CreateRef(ctx, plan.Dir, plan.Branch.Ref, plan.Branch.Start); err != nil {
		return errs.Failure(errs.CodeGit, fmt.Sprintf(
			"could not create the site branch %s at %s, so the push sent nothing",
			plan.Branch.Branch, export.PushBaselineFile), err)
	}
	plan.Branch.Exists, plan.Branch.FromFile = true, false
	if err := export.RemovePushBaseline(plan.Dir); err != nil {
		r.warn("Could not remove %s, which the site branch replaces: %v", export.PushBaselineFile, err)
	}
	return nil
}

// preflight is one preflight in progress.
type preflight struct {
	opts Options
	r    reporter
	p    *Prepared
}

func (pf *preflight) url() string { return pf.p.Plan.Config.Site.URL }

// connect resolves the export's credentials and checks that the site
// answers with them.
func (pf *preflight) connect(ctx context.Context) error {
	config := pf.p.Plan.Config
	cred, err := pf.opts.credentials(pf.r).Lookup(ctx, creds.Request{
		Host: site.ExtractHost(config.Site.URL), ExportDir: pf.p.Plan.Dir,
	})
	if err != nil {
		return err
	}
	pf.r.note("Connecting to %s...\n", config.Site.URL)
	client := site.NewClient(config.Site.URL, cred.Key, cred.Secret.Reveal())
	if err = client.Ping(ctx); err != nil {
		return site.Classify("connect", err)
	}
	pf.r.step("Connected")
	pf.p.Client, pf.p.Fetcher = client, history.NewFetcher(client, config)
	return nil
}

// checkPresence refuses a push of a type whose DocType only some sites
// have, such as Flow's, to a site without it (ADR 0013).
func (pf *preflight) checkPresence(ctx context.Context) error {
	var asked []site.EntityType
	for _, c := range pf.p.Changes {
		def, _ := site.Lookup(c.Type)
		if def.Presence != site.PresenceDocTypeListed || slices.Contains(asked, c.Type) {
			continue
		}
		asked = append(asked, c.Type)
		present, err := pf.p.Fetcher.Present(ctx, def)
		if err != nil {
			return site.Classify("check the site's DocTypes", err)
		}
		if !present {
			return errs.Refused(errs.CodeDoctypeMissing, fmt.Sprintf(
				"the site has no %s DocType (Frappe %s or later), so the push changed nothing",
				def.Doctype, def.MinFrappe)).
				WithHint(fmt.Sprintf("push to a site on Frappe %s or later, or set %s = false under "+
					"[sync.entities] in site.toml", def.MinFrappe, def.Type))
		}
	}
	return nil
}

// readSite reads the site's copy of every changed document and refuses
// the push when any of them is not what the site branch's tip says: an
// update or delete whose modified moved or whose document is gone, or a
// create of a document the site already has. With --force an update's
// moved modified is allowed and the update sends the site's current one;
// a delete is never forced.
func (pf *preflight) readSite(ctx context.Context) error {
	var conflicts []string
	for i := range pf.p.Changes {
		c := &pf.p.Changes[i]
		if c.Name == "" {
			continue // a row to create without a name: the site names it
		}
		doc, err := pf.p.Client.GetDoc(ctx, c.Doctype, c.Name)
		switch {
		case err == nil:
			c.Site = doc
		case !site.IsNotFound(err):
			return site.Classify(fmt.Sprintf("read %s %s", c.Doctype, c.Name), err)
		}
		if why := pf.compare(c); why != "" {
			conflicts = append(conflicts, fmt.Sprintf("%s %s %s", c.Doctype, c.Name, why))
		}
	}
	if len(conflicts) == 0 {
		return nil
	}
	return errs.Refused(errs.CodeSiteChanged, fmt.Sprintf(
		"%s changed on the site since the last pull, so the push changed nothing: %s",
		count(len(conflicts), "document"), listed(conflicts, "; "))).
		WithHint("weg remote pull, then push again; --force sends edits over site changes, never deletions")
}

// compare checks c against the site's copy and says how it conflicts, or
// "" when it does not. It sets SendModified and AlreadyGone.
func (pf *preflight) compare(c *Checked) string {
	found := c.Site != nil
	current, _ := c.Site["modified"].(string)
	switch c.Action {
	case Create:
		if found {
			return "already on the site"
		}
	case Update:
		if !found {
			return "deleted on the site"
		}
		c.SendModified = c.Modified
		if current == c.Modified {
			return ""
		}
		if !pf.opts.Force {
			return moved(current, c.Modified)
		}
		pf.r.warn("%s %s changed on the site; --force sends the edit over it", c.Doctype, c.Name)
		c.SendModified = current
	case Delete:
		if !found {
			c.AlreadyGone = true
			return ""
		}
		if current != c.Modified {
			return moved(current, c.Modified)
		}
	}
	return ""
}

// moved describes a modified that is not the site branch's.
func moved(current, base string) string {
	if base == "" {
		base = "none"
	}
	return fmt.Sprintf("changed on the site (site %s, site branch %s)", current, base)
}

// authorizeDeletions asks before the push deletes anything from the site:
// whole documents, and the child table rows an update drops. --allow-delete
// authorizes them all and a dry run asks nothing. Without a person to ask
// the push is refused; a declined deletion holds its whole change back.
func (pf *preflight) authorizeDeletions(context.Context) error {
	deleting, lines := pf.p.deletions()
	if len(deleting) == 0 || pf.opts.AllowDelete || pf.opts.DryRun {
		return nil
	}
	pf.r.warn("Will delete from %s:", pf.url())
	for _, line := range lines {
		pf.r.warn("  %s", line)
	}
	if pf.opts.Confirm == nil {
		return errs.Refused(errs.CodeNeedsConfirmation, fmt.Sprintf(
			"the push would delete %s from %s; pass --allow-delete",
			count(len(lines), "document or row", "documents or rows"), pf.url())).
			WithHint("run the push in a terminal to confirm, or pass --allow-delete")
	}
	ok, err := pf.opts.Confirm(fmt.Sprintf("Delete %s from %s?",
		count(len(lines), "document or row", "documents or rows"), pf.url()))
	if err != nil {
		return err
	}
	if !ok {
		for _, c := range deleting {
			c.Declined = true
		}
		pf.r.warn("Holding back %s that delete", count(len(deleting), "change"))
	}
	return nil
}

// deletions returns the changes that delete from the site, the plan's
// Deletions less the deletes of documents already gone, and one line per
// document or row they delete.
func (p *Prepared) deletions() (deleting []*Checked, lines []string) {
	for i := range p.Changes {
		c := &p.Changes[i]
		switch {
		case c.Action == Delete && !c.AlreadyGone:
			lines = append(lines, c.Doctype+" "+c.Name)
		case c.Action == Update && len(c.RowDeletions) > 0:
			for _, row := range c.RowDeletions {
				lines = append(lines, c.Doctype+" "+c.Name+" "+row)
			}
		default:
			continue
		}
		deleting = append(deleting, c)
	}
	return deleting, lines
}

// count is n and the noun, plural unless n is 1. The plural is noun+"s"
// unless given.
func count(n int, noun string, plural ...string) string {
	if n == 1 {
		return "1 " + noun
	}
	if len(plural) > 0 {
		return fmt.Sprintf("%d %s", n, plural[0])
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
