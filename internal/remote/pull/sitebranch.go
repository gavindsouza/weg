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
	// HEAD are local work.
	baseline bool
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
// A team shares the site branch through its git remote, so a pull refuses
// while a remote's copy of the branch holds commits the local one lacks;
// weg never fetches or sends to the git remote itself. Without a local
// branch, a remote's copy is the start, and the branch is created when the
// pull lands. An export made before the site branch has neither; its first
// pull starts the branch at the push baseline when that is an ancestor of
// HEAD, and at HEAD when there is no push baseline. A push baseline that is
// not a commit, or not an ancestor of HEAD, is refused: starting at HEAD
// would record unpushed local commits as the site's.
func (e *engine) openSiteRef(ctx context.Context, dir string, config *remote.SiteConfig) (siteRef, error) {
	s, err := e.newSiteRef(ctx, dir, config)
	if err != nil {
		return s, err
	}
	remotes, err := e.git.RemoteRefs(ctx, dir, s.branch)
	if err != nil {
		return s, err
	}
	if tip, ok := e.git.RevParse(ctx, dir, s.ref); ok {
		s.start, s.exists, s.baseline = tip, true, true
		return s, e.refuseBehind(ctx, dir, s, remotes)
	}
	if len(remotes) > 0 {
		s.start, err = e.newestRemote(ctx, dir, s, remotes)
		s.baseline = err == nil
		return s, err
	}
	head := e.git.Head(ctx, dir)
	s.start = head
	base, ok := export.ReadPushBaseline(dir)
	if !ok || base == "" || head == "" {
		return s, nil
	}
	commit, ok := e.git.RevParse(ctx, dir, base)
	if !ok {
		return s, unknownBaseline(s.branch, base, "is not a commit here")
	}
	isAncestor, err := e.git.IsAncestor(ctx, dir, commit, head)
	if err != nil {
		return s, errs.Failure(errs.CodeGit, "could not compare the push baseline with HEAD", err)
	}
	if !isAncestor {
		return s, unknownBaseline(s.branch, base, "is not an ancestor of HEAD")
	}
	s.start, s.baseline = commit, true
	return s, nil
}

// unknownBaseline is the refusal, with exit 3, for an export without a site
// branch whose push baseline base cannot start one, for the reason why.
func unknownBaseline(branch, base, why string) error {
	return errs.Refused(errs.CodeUnknownPushBaseline, fmt.Sprintf(
		"the push baseline %s in %s %s, so where the site branch %s starts is unknown and the pull changed nothing",
		base, export.PushBaselineFile, why, branch)).
		WithHint(fmt.Sprintf("create it at the last commit whose files match the site (git branch %s <commit>), "+
			"or remove %s if HEAD holds no unpushed work, then pull again", branch, export.PushBaselineFile))
}

// refuseBehind refuses, with exit 3, a site branch that lacks commits of a
// remote's copy of it.
func (e *engine) refuseBehind(ctx context.Context, dir string, s siteRef, remotes []gitx.Ref) error {
	for _, r := range remotes {
		contained, err := e.git.IsAncestor(ctx, dir, r.OID, s.start)
		if err != nil {
			return errs.Failure(errs.CodeGit, "could not compare "+s.branch+" with "+r.Name, err)
		}
		if contained {
			continue
		}
		behind, err := e.git.IsAncestor(ctx, dir, s.start, r.OID)
		if err != nil {
			return errs.Failure(errs.CodeGit, "could not compare "+s.branch+" with "+r.Name, err)
		}
		return behindError(s.branch, r.Name, behind)
	}
	return nil
}

// newestRemote returns the commit of the remote copy of the site branch
// that every other copy is an ancestor of, or refuses when the copies have
// diverged.
func (e *engine) newestRemote(ctx context.Context, dir string, s siteRef, remotes []gitx.Ref) (string, error) {
	newest := remotes[0]
	for _, r := range remotes[1:] {
		if r.OID == newest.OID {
			continue
		}
		ahead, err := e.git.IsAncestor(ctx, dir, newest.OID, r.OID)
		if err != nil {
			return "", errs.Failure(errs.CodeGit, "could not compare "+newest.Name+" with "+r.Name, err)
		}
		if ahead {
			newest = r
			continue
		}
		contained, err := e.git.IsAncestor(ctx, dir, r.OID, newest.OID)
		if err != nil {
			return "", errs.Failure(errs.CodeGit, "could not compare "+newest.Name+" with "+r.Name, err)
		}
		if !contained {
			return "", errs.Refused(errs.CodeSiteBranchBehind, fmt.Sprintf(
				"the team's copies of the site branch, %s and %s, have diverged, so the pull changed nothing",
				shortRef(newest.Name), shortRef(r.Name))).
				WithHint(fmt.Sprintf("create %s from one, merge the other into it, then pull again", s.branch))
		}
	}
	return newest.OID, nil
}

// behindError is the refusal for a site branch that lacks commits of the
// remote-tracking ref remote: behind it, or diverged from it.
func behindError(branch, remoteRef string, behind bool) error {
	short := shortRef(remoteRef)
	name, _, _ := strings.Cut(short, "/")
	if behind {
		return errs.Refused(errs.CodeSiteBranchBehind, fmt.Sprintf(
			"the site branch %s is behind %s, so the pull changed nothing: the team pulled since", branch, short)).
			WithHint(fmt.Sprintf("git fetch %s %s:%s, then pull again", name, branch, branch))
	}
	return errs.Refused(errs.CodeSiteBranchBehind, fmt.Sprintf(
		"the site branch %s and %s have diverged, so the pull changed nothing", branch, short)).
		WithHint(fmt.Sprintf("git switch %s && git merge %s && git switch -, then pull again", branch, short))
}

// shortRef is a remote-tracking ref without its refs/remotes/ prefix.
func shortRef(ref string) string {
	return strings.TrimPrefix(ref, "refs/remotes/")
}

// writer returns a fast-import replay onto the site branch from its start.
func (e *engine) writer(dir string, s siteRef) *gitx.FastImport {
	return e.git.FastImportRef(dir, s.ref, s.start, s.exists)
}

// siteState is the site's current state as one commit records it: every
// entity file and its sibling files, modules.txt, site.toml with the sync
// time as last_sync and .weg/.gitignore, with the files the site no longer
// has removed, siblings included. It is built from the fetch alone, so
// nothing else in the working tree enters it.
type siteState struct {
	entities []remote.Entity
	secrets  map[remote.EntityType]remote.Secrets // the Password fields each type's export leaves out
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
	}
	rc.Removed = withSiblings(s.removed)
	mods := make(map[string]bool)
	for _, ent := range s.entities {
		if err := export.CheckExportPath(ent.FilePath); err != nil {
			return rc, fmt.Errorf("failed to write %s: %w", ent.Name, err)
		}
		writes, empty, err := export.EntityFiles(ent.Type, ent.FilePath, ent.Data, s.secrets[ent.Type])
		if err != nil {
			return rc, fmt.Errorf("failed to write %s: %w", ent.Name, err)
		}
		rc.Writes = append(rc.Writes, writes...)
		rc.Removed = append(rc.Removed, empty...)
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
		if err := e.refuseDirty(ctx, dir, tip); err != nil {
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

// refuseDirty refuses, with exit 3, a pull to tip whose merge would change
// a path with staged, unstaged or untracked changes: every path the site
// branch changed since it parted from HEAD, which is more than this pull's
// replay when HEAD lacks earlier commits of the site branch. A merge that is
// not a fast-forward is also refused while anything is staged, since git
// does not merge over a staged change.
func (e *engine) refuseDirty(ctx context.Context, dir, tip string) error {
	head := e.git.Head(ctx, dir)
	if head == "" {
		out, err := e.git.ListTree(ctx, dir, tip, true)
		if err != nil {
			return errs.Failure(errs.CodeGit, "could not list the files the pull changes", err)
		}
		return e.refuseDirtyPaths(ctx, dir, nulSplit(out))
	}
	upToDate, err := e.git.IsAncestor(ctx, dir, tip, head)
	if err != nil {
		return errs.Failure(errs.CodeGit, "could not compare HEAD with the site branch", err)
	}
	if upToDate {
		return nil
	}
	out, err := e.git.DiffNameOnly(ctx, dir, "", head+"..."+tip)
	if err != nil {
		return errs.Failure(errs.CodeGit, "could not list the files the pull changes", err)
	}
	if err = e.refuseDirtyPaths(ctx, dir, nulSplit(out)); err != nil {
		return err
	}
	fastForward, err := e.git.IsAncestor(ctx, dir, head, tip)
	if err != nil {
		return errs.Failure(errs.CodeGit, "could not compare HEAD with the site branch", err)
	}
	if fastForward {
		return nil
	}
	staged, err := e.git.HasStaged(ctx, dir)
	if err != nil || !staged {
		return err
	}
	return errs.Refused(errs.CodeUncommittedChanges,
		"the pull merges into local commits, and git does not merge while changes are staged, so it changed nothing").
		WithHint("commit the staged changes, or unstage them with git restore --staged, then pull again")
}

// refuseDirtyPaths refuses, with exit 3, when any of paths has staged,
// unstaged or untracked changes.
func (e *engine) refuseDirtyPaths(ctx context.Context, dir string, paths []string) error {
	dirty, err := e.git.DirtyPaths(ctx, dir, paths)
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
