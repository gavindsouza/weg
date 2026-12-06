/*
Copyright © 2025 Gavin <me@gavv.in>
*/

// Package push sends an export's local commits to its remote site: what
// HEAD changed since the site branch's tip, the last state the site was
// known to hold.
package push

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/project"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/history"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/remote/sitebranch"
	"github.com/gavindsouza/weg/internal/run"
)

// shownEntries is how many entries a refusal names.
const shownEntries = 10

// Action is what a push does to one document on the site.
type Action string

// The actions.
const (
	Create Action = "create"
	Update Action = "update"
	Delete Action = "delete"
)

// Change is one document a push writes: a whole document, or one row of a
// type exported as rows of one file per DocType (Custom Field, Property
// Setter).
type Change struct {
	Type    site.EntityType
	Doctype string // the Frappe doctype
	Name    string // the document's name; "" for a row to create without one
	// Path is the document's file at HEAD, or at the site branch's tip for
	// a delete. BasePath is its file at the tip when the document moved.
	Path, BasePath string
	Action         Action
	// Local is the document assembled at HEAD, Base at the tip.
	Local, Base map[string]any
	// Modified is Base's modified, unchanged: the site's copy a write is
	// based on.
	Modified string
	// RowsFile is the per-DocType file a row is exported in; "" for a
	// whole document.
	RowsFile string
	// RowDeletions are the child table rows of Base that an update drops,
	// such as "fields row isbn".
	RowDeletions []string
}

// Plan is what a push of the export would send, and what refuses it.
type Plan struct {
	Dir    string // the export's root, relative to the current directory
	Config *site.SiteConfig
	Branch sitebranch.Ref // the site branch; Branch.Start is the tip the plan diffs from
	Head   string
	// Behind says HEAD lacks the tip: the diff would undo site changes.
	Behind  bool
	Changes []Change
	// Excluded are the files of changes left out: outside [scope] or of a
	// type the export does not sync. Dirty are the files of Changes with
	// uncommitted changes. Invalid names each pushed file that is not a
	// document, with why.
	Excluded, Dirty, Invalid []string
	// Staged says the index holds changes; Merging that a merge is in
	// progress. Either stops the merge a push records.
	Staged, Merging bool
}

// LoadOptions are the inputs of Load.
type LoadOptions struct {
	Dir    string // where to look for the export; "" is the current directory
	Runner run.Runner
}

// Load plans a push of the export at or above opts.Dir: the documents
// HEAD changed since the site branch's tip. It reads only git and the
// export, never the site or the credentials. It refuses when the site
// branch cannot be the plan's base; Check names what else stops a push.
func Load(ctx context.Context, opts LoadOptions) (*Plan, error) {
	start := opts.Dir
	if start == "" {
		start = "."
	}
	found, err := project.Find(start, project.Export)
	if err != nil {
		return nil, err
	}
	dir, err := found.RelFrom(".")
	if err != nil {
		return nil, err
	}
	config, err := site.LoadSiteConfig(dir)
	if err != nil {
		return nil, errs.Failure(errs.CodeConfig, "failed to read site.toml", err)
	}
	git := gitx.New(opts.Runner)
	ref, err := sitebranch.Open(ctx, git, dir, config, "push")
	if err != nil {
		return nil, err
	}
	p := &Plan{Dir: dir, Config: config, Branch: ref, Head: git.Head(ctx, dir)}
	if err = p.checkStart(ctx, git); err != nil {
		return nil, err
	}
	if err = p.diff(ctx, git); err != nil {
		return nil, err
	}
	return p, p.readWorkTree(ctx, git)
}

// checkStart refuses a site branch that is not a known site state here:
// one the team has but this clone has no branch for, or none at all.
// Starting from HEAD would record local commits as pushed.
func (p *Plan) checkStart(ctx context.Context, git gitx.Git) error {
	if p.Branch.Exists {
		return nil
	}
	remotes, err := git.RemoteRefs(ctx, p.Dir, p.Branch.Branch)
	if err != nil {
		return err
	}
	if len(remotes) > 0 {
		from := remotes[0].Name
		for _, r := range remotes {
			if r.OID == p.Branch.Start {
				from = r.Name
			}
		}
		from = strings.TrimPrefix(from, "refs/remotes/")
		return errs.Refused(errs.CodeNeedsPull, fmt.Sprintf(
			"the site branch %s exists only as %s, so the push sent nothing", p.Branch.Branch, from)).
			WithHint(fmt.Sprintf("git branch %s %s, then push again", p.Branch.Branch, from))
	}
	if !p.Branch.Baseline {
		return errs.Refused(errs.CodeNeedsPull, fmt.Sprintf(
			"the export has no site branch %s, so what the site holds is unknown and the push sent nothing",
			p.Branch.Branch)).
			WithHint("run weg remote pull first")
	}
	return nil
}

// diff fills Behind, Changes, Excluded and Invalid from the files at the
// tip and at HEAD.
func (p *Plan) diff(ctx context.Context, git gitx.Git) error {
	tip := p.Branch.Start
	if p.Head == "" {
		p.Behind = true
	} else {
		contained, err := git.IsAncestor(ctx, p.Dir, tip, p.Head)
		if err != nil {
			return errs.Failure(errs.CodeGit, "could not compare HEAD with the site branch", err)
		}
		p.Behind = !contained
	}
	baseFiles, err := export.ReadCommittedFilesAt(ctx, git, p.Dir, tip)
	if err != nil {
		return err
	}
	localFiles, err := export.ReadCommittedFilesAt(ctx, git, p.Dir, p.Head)
	if err != nil {
		return err
	}
	paths := touched(baseFiles, localFiles)
	base := readSide(baseFiles, paths, false)
	local := readSide(localFiles, paths, true)
	p.Invalid = append(base.invalid, local.invalid...)
	for _, c := range pair(base, local) {
		if p.excluded(c) {
			p.Excluded = append(p.Excluded, c.Path)
			continue
		}
		p.Changes = append(p.Changes, c)
	}
	slices.Sort(p.Excluded)
	p.Excluded = slices.Compact(p.Excluded)
	return nil
}

// excluded reports whether c lies outside the export's [scope], at either
// of its files, or is of a type the export does not sync: narrowing what
// an export covers never pushes or deletes.
func (p *Plan) excluded(c Change) bool {
	return !site.Enabled(p.Config, c.Type) ||
		!history.InScope(p.Config, c.Path) ||
		(c.BasePath != "" && !history.InScope(p.Config, c.BasePath))
}

// readWorkTree fills Dirty, Staged and Merging.
func (p *Plan) readWorkTree(ctx context.Context, git gitx.Git) error {
	var paths []string
	for _, c := range p.Changes {
		for _, at := range []string{c.Path, c.BasePath} {
			if at != "" {
				paths = append(append(paths, at), export.SiblingPaths(c.Type, at)...)
			}
		}
	}
	slices.Sort(paths)
	dirty, err := git.DirtyPaths(ctx, p.Dir, slices.Compact(paths))
	if err != nil {
		return err
	}
	p.Dirty = dirty
	if p.Staged, err = git.HasStaged(ctx, p.Dir); err != nil {
		return err
	}
	_, p.Merging = git.RevParse(ctx, p.Dir, "MERGE_HEAD")
	return nil
}

// Deletions returns the changes that delete on the site: the deletes, and
// the updates that drop child table rows.
func (p *Plan) Deletions() []Change {
	var out []Change
	for _, c := range p.Changes {
		if c.Action == Delete || (c.Action == Update && len(c.RowDeletions) > 0) {
			out = append(out, c)
		}
	}
	return out
}

// CheckLocal refuses, with exit 3, a push the export itself stops: a
// pushed file that is not a document, staged changes or a merge in
// progress, or uncommitted changes to a pushed file. It does not look at
// Behind; Check does.
func (p *Plan) CheckLocal() error {
	if len(p.Invalid) > 0 {
		return errs.Refused(errs.CodeInvalidDocument, fmt.Sprintf(
			"%d pushed files are not valid documents, so the push sent nothing: %s",
			len(p.Invalid), named(p.Invalid))).
			WithHint("fix them and commit, then push again")
	}
	if p.Merging {
		return errs.Refused(errs.CodeUncommittedChanges,
			"a push records a merge commit and git does not merge while a merge is in progress, "+
				"so the push sent nothing").
			WithHint("finish the merge with git commit, or abort it with git merge --abort, then push again")
	}
	if p.Staged {
		return errs.Refused(errs.CodeUncommittedChanges,
			"a push records a merge commit and git does not merge while changes are staged, "+
				"so the push sent nothing").
			WithHint("commit the staged changes, or unstage them with git restore --staged, then push again")
	}
	return sitebranch.DirtyRefusal(p.Dirty, "push")
}

// Check refuses, with exit 3, everything CheckLocal does and a HEAD that
// lacks the site branch's tip: pushing it would undo the site's changes.
func (p *Plan) Check() error {
	if err := p.CheckLocal(); err != nil {
		return err
	}
	if p.Behind {
		return errs.Refused(errs.CodeNeedsPull, fmt.Sprintf(
			"HEAD lacks commits of the site branch %s, so the push sent nothing: it would undo the site's changes",
			p.Branch.Branch)).
			WithHint(fmt.Sprintf("weg remote pull, or git merge %s, then push again", p.Branch.Branch))
	}
	return nil
}

// named lists up to shownEntries entries, and how many more there are.
func named(entries []string) string { return listed(entries, ", ") }

// listed lists up to shownEntries entries joined by sep, and how many more
// there are.
func listed(entries []string, sep string) string {
	list := strings.Join(entries[:min(len(entries), shownEntries)], sep)
	if more := len(entries) - shownEntries; more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return list
}
