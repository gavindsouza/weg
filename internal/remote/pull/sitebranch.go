/*
Copyright © 2025 Gavin <me@gavv.in>

The export's site branch: where a clone or pull records what the site says,
and how it reaches the branch the user works on.
*/

package pull

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	remote "github.com/gavindsouza/weg/internal/remote/site"
)

// shownPaths is how many paths a refusal names.
const shownPaths = 10

// siteRef is the export's site branch, weg/site/<name>, as a clone or pull
// starts from it. Like a remote-tracking branch it holds only what the site
// said; a pull replays onto it and then merges it into the working branch.
type siteRef struct {
	branch string // weg/site/<name>
	ref    string // refs/heads/weg/site/<name>
	start  string // the commit the replay builds on; "" for a root commit
	exists bool   // the ref exists, at start

	// baseline says start is a known site state, so the changes from it to
	// HEAD are local work. err says local work cannot be told at all.
	baseline bool
	err      error
}

// newSiteRef names the site branch of the export at dir for config and
// checks that git takes the name. A clone records the directory it was
// given as the site's name, which may be a path: its last element names
// the branch. Without a name the export's directory does.
func (e *engine) newSiteRef(ctx context.Context, dir string, config *remote.SiteConfig) (siteRef, error) {
	name := config.Site.Name
	if name == "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return siteRef{}, fmt.Errorf("failed to resolve %s: %w", dir, err)
		}
		name = abs
	}
	branch := export.SiteBranch(filepath.Base(filepath.Clean(name)))
	if err := e.git.CheckBranchName(ctx, dir, branch); err != nil {
		return siteRef{}, errs.Failure(errs.CodeConfig,
			fmt.Sprintf("the site name %q in %s gives no valid git branch name", name, export.SiteFile), err)
	}
	return siteRef{branch: branch, ref: "refs/heads/" + branch}, nil
}

// openSiteRef finds where a pull's replay starts: the site branch's tip.
// An export made before the site branch has none; its first pull starts the
// branch at the push baseline when that is an ancestor of HEAD, and at HEAD
// otherwise.
func (e *engine) openSiteRef(ctx context.Context, dir string, config *remote.SiteConfig) (siteRef, error) {
	s, err := e.newSiteRef(ctx, dir, config)
	if err != nil {
		return s, err
	}
	if tip, ok := e.git.RevParse(ctx, dir, s.ref); ok {
		s.start, s.exists, s.baseline = tip, true, true
		return s, nil
	}
	head := e.git.Head(ctx, dir)
	s.start = head
	base, ok := export.ReadPushBaseline(dir)
	if !ok || base == "" || head == "" {
		return s, nil
	}
	commit, ok := e.git.RevParse(ctx, dir, base)
	if !ok {
		s.err = fmt.Errorf("the push baseline %s in %s is not a commit here", base, export.PushBaselineFile)
		return s, nil
	}
	isAncestor, err := e.git.IsAncestor(ctx, dir, commit, head)
	if err != nil {
		return s, errs.Failure(errs.CodeGit, "could not compare the push baseline with HEAD", err)
	}
	if !isAncestor {
		s.err = fmt.Errorf("the push baseline %s in %s is not an ancestor of HEAD", base, export.PushBaselineFile)
		return s, nil
	}
	s.start, s.baseline = commit, true
	return s, nil
}

// writer returns a fast-import replay onto the site branch from its start.
func (e *engine) writer(dir string, s siteRef) *gitx.FastImport {
	return e.git.FastImportRef(dir, s.ref, s.start, s.exists)
}

// siteState is the site's current state as one commit records it: every
// entity file, modules.txt, site.toml with the sync time as last_sync and
// .weg/.gitignore, with the files the site no longer has removed. It is
// built from the fetch alone, so nothing else in the working tree enters it.
type siteState struct {
	entities []remote.Entity
	config   *remote.SiteConfig
	until    time.Time
	removed  []string
	clone    bool // an empty clone still records an empty modules.txt
}

// commit returns the site-state commit with author ("" for the configured
// one) and message.
func (s siteState) commit(author, msg string) (gitx.ReplayCommit, error) {
	rc := gitx.ReplayCommit{Author: author, Message: msg, Label: "the site's current state"}
	for _, p := range s.removed {
		if err := export.CheckExportPath(p); err != nil {
			return rc, err
		}
		rc.Removed = append(rc.Removed, p)
	}
	mods := make(map[string]bool)
	for _, ent := range s.entities {
		if err := export.CheckExportPath(ent.FilePath); err != nil {
			return rc, fmt.Errorf("failed to write %s: %w", ent.Name, err)
		}
		data, err := export.EncodeEntity(ent.Data)
		if err != nil {
			return rc, fmt.Errorf("failed to write %s: %w", ent.Name, err)
		}
		rc.Writes = append(rc.Writes, gitx.FileWrite{Path: ent.FilePath, Mode: gitx.ModeFile, Data: data})
		mods[ent.Module] = true
	}
	switch {
	case len(s.entities) > 0:
		rc.Writes = append(rc.Writes,
			gitx.FileWrite{Path: export.ModulesFile, Mode: gitx.ModeFile, Data: export.ModulesBytes(mods)})
	case s.clone:
		rc.Writes = append(rc.Writes, gitx.FileWrite{Path: export.ModulesFile, Mode: gitx.ModeFile})
	}
	config := *s.config
	config.Sync.LastSync = s.until
	data, err := config.Encode()
	if err != nil {
		return rc, err
	}
	rc.State = []gitx.FileWrite{
		{Path: export.SiteFile, Mode: gitx.ModeFile, Data: data},
		{Path: export.StateIgnoreFile, Mode: gitx.ModeFile, Data: []byte(export.StateIgnore)},
	}
	return rc, nil
}

// land ends the replay on the site branch and brings it into the working
// branch of the export at dir. A stream fast-import fails keeps nothing,
// and a pull that would change a file with uncommitted changes is refused
// before anything changes. Otherwise the site branch moves to the replayed
// tip and is merged in: on a clone's unborn branch as a fast-forward, else
// as git merge would, so committed local work survives and a conflict stops
// the pull with the site branch moved, as after a git fetch. Then the push
// baseline follows the site branch and the version cache goes.
func (e *engine) land(ctx context.Context, dir string, s siteRef, w replayWriter, clone bool) error {
	tip, err := w.End(ctx)
	if err != nil {
		return fmt.Errorf("fast-import failed after streaming %d commits; none were kept: %w", w.Made(), err)
	}
	if tip == "" {
		return nil
	}
	if !clone {
		if err := e.refuseDirty(ctx, dir, s.start, tip); err != nil {
			if discardErr := w.Discard(ctx); discardErr != nil {
				e.warn("Could not drop the replay's scratch ref: %v", discardErr)
			}
			return err
		}
	}
	if err := w.Publish(ctx); err != nil {
		return err
	}
	if err := e.mergeSite(ctx, dir, s); err != nil {
		return err
	}
	// The legacy push diffs HEAD against the push baseline, so until push
	// works from the site branch the baseline mirrors it: everything on the
	// site branch is the site's already.
	if err := export.WritePushBaseline(dir, tip); err != nil {
		e.warn("Could not record the push baseline: %v", err)
	}
	// One left behind only takes disk space, and the next run replaces it.
	_ = export.RemoveCache(dir)
	return nil
}

// refuseDirty refuses, with exit 3, a pull from start to tip that changes a
// path with staged, unstaged or untracked changes.
func (e *engine) refuseDirty(ctx context.Context, dir, start, tip string) error {
	if start == tip {
		return nil
	}
	var out []byte
	var err error
	if start == "" {
		out, err = e.git.ListTree(ctx, dir, tip, true)
	} else {
		out, err = e.git.DiffNameOnly(ctx, dir, "", start, tip)
	}
	if err != nil {
		return errs.Failure(errs.CodeGit, "could not list the files the pull changes", err)
	}
	dirty, err := e.git.DirtyPaths(ctx, dir, nulSplit(out))
	if err != nil || len(dirty) == 0 {
		return err
	}
	named := dirty[:min(len(dirty), shownPaths)]
	list := strings.Join(named, ", ")
	if more := len(dirty) - len(named); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return errs.Refused(errs.CodeUncommittedChanges, fmt.Sprintf(
		"the pull would change %d files with uncommitted changes, so it changed nothing: %s", len(dirty), list)).
		WithHint("commit or stash them, then pull again")
}

// mergeSite merges the site branch into the working branch.
func (e *engine) mergeSite(ctx context.Context, dir string, s siteRef) error {
	var err error
	if e.git.Head(ctx, dir) == "" {
		err = e.git.MergeFastForwardOnly(ctx, dir, s.ref)
	} else {
		err = e.git.Merge(ctx, dir, s.ref)
	}
	if err == nil {
		return nil
	}
	if _, conflicted := e.git.RevParse(ctx, dir, "MERGE_HEAD"); conflicted {
		return errs.Failure(errs.CodeGit,
			"the site's changes conflict with local commits; resolve the merge (git status) and commit", err)
	}
	return errs.Failure(errs.CodeGit, fmt.Sprintf(
		"could not merge %s, which holds the pulled changes; run git merge %s once git allows it", s.branch, s.branch), err)
}

// nulSplit splits NUL-terminated git output into its entries.
func nulSplit(out []byte) []string {
	var paths []string
	for p := range strings.SplitSeq(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}
