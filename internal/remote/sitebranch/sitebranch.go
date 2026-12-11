/*
Copyright © 2025 Gavin <me@gavv.in>
*/

// Package sitebranch is the export's site branch: where a clone, pull or
// push records what the site says, and how it reaches the branch the user
// works on.
package sitebranch

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// shownPaths is how many paths a refusal names.
const shownPaths = 10

// Ref is the export's site branch, weg/site/<name>, as a clone or pull
// starts from it. Like a remote-tracking branch it holds only what the site
// said; a pull replays onto it and then merges it into the working branch.
type Ref struct {
	Branch string // weg/site/<name>
	Ref    string // refs/heads/weg/site/<name>
	Start  string // the commit the replay builds on; "" for a root commit
	Exists bool   // the ref exists, at Start

	// Baseline says Start is a known site state, so the changes from it to
	// HEAD are local work.
	Baseline bool
	// FromFile says Start came from the push baseline file of an export
	// made before the site branch, which has no branch yet.
	FromFile bool
}

// Name names the site branch of the export at dir for config and checks
// that git takes the name. A clone records the directory it was given as
// the site's name, which may be a path: its last element names the branch.
// Without a name the export's directory does.
func Name(ctx context.Context, git gitx.Git, dir string, config *site.SiteConfig) (Ref, error) {
	name := config.Site.Name
	if name == "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return Ref{}, fmt.Errorf("failed to resolve %s: %w", dir, err)
		}
		name = abs
	}
	branch := export.SiteBranch(filepath.Base(filepath.Clean(name)))
	if err := git.CheckBranchName(ctx, dir, branch); err != nil {
		return Ref{}, errs.Failure(errs.CodeConfig,
			fmt.Sprintf("the site name %q in %s gives no valid git branch name", name, export.SiteFile), err)
	}
	return Ref{Branch: branch, Ref: "refs/heads/" + branch}, nil
}

// Open finds where an op ("pull" or "push") starts: the site branch's tip.
// It refuses first while the site branch is checked out. A team shares
// the site branch through its git remote, so op refuses while a remote's
// copy of the branch holds commits the local one lacks;
// weg never fetches or sends to the git remote itself. Without a local
// branch, a remote's copy is the start, and the branch is created when the
// pull lands. An export made before the site branch has neither; its first
// pull or push starts the branch at the push baseline file's commit when
// that is an ancestor of HEAD (FromFile), and at HEAD when there is no such
// file; the pull or push that creates the branch then removes the file. A
// push baseline that is not a commit, or not an ancestor of HEAD, is
// refused: starting at HEAD would record unpushed local commits as the
// site's.
func Open(ctx context.Context, git gitx.Git, dir string, config *site.SiteConfig, op string) (Ref, error) {
	s, err := Name(ctx, git, dir, config)
	if err != nil {
		return s, err
	}
	if err = refuseCheckedOut(ctx, git, dir, s, op); err != nil {
		return s, err
	}
	remotes, err := git.RemoteRefs(ctx, dir, s.Branch)
	if err != nil {
		return s, err
	}
	if tip, ok := git.RevParse(ctx, dir, s.Ref); ok {
		s.Start, s.Exists, s.Baseline = tip, true, true
		return s, refuseBehind(ctx, git, dir, s, remotes, op)
	}
	if len(remotes) > 0 {
		s.Start, err = newestRemote(ctx, git, dir, s, remotes, op)
		s.Baseline = err == nil
		return s, err
	}
	head := git.Head(ctx, dir)
	s.Start = head
	base, ok := export.ReadPushBaseline(dir)
	if !ok || base == "" || head == "" {
		return s, nil
	}
	commit, ok := git.RevParse(ctx, dir, base)
	if !ok {
		return s, unknownBaseline(s.Branch, base, "is not a commit here", op)
	}
	isAncestor, err := git.IsAncestor(ctx, dir, commit, head)
	if err != nil {
		return s, errs.Failure(errs.CodeGit, "could not compare the push baseline with HEAD", err)
	}
	if !isAncestor {
		return s, unknownBaseline(s.Branch, base, "is not an ancestor of HEAD", op)
	}
	s.Start, s.Baseline, s.FromFile = commit, true, true
	return s, nil
}

// unknownBaseline is the refusal, with exit 3, for an export without a site
// branch whose push baseline base cannot start one, for the reason why.
func unknownBaseline(branch, base, why, op string) error {
	return errs.Refused(errs.CodeUnknownPushBaseline, fmt.Sprintf(
		"the push baseline %s in %s %s, so where the site branch %s starts is unknown and the %s changed nothing",
		base, export.PushBaselineFile, why, branch, op)).
		WithHint(fmt.Sprintf("create it at the last commit whose files match the site (git branch %s <commit>), "+
			"or remove %s if HEAD holds no unpushed work, then %s again", branch, export.PushBaselineFile, op))
}

// refuseCheckedOut refuses, with exit 3, an op while HEAD names the site
// branch: the op moves that branch with update-ref, which leaves the index
// and work tree behind, and its merge then finds nothing to do. A HEAD
// detached at the branch's commit names no branch and passes.
func refuseCheckedOut(ctx context.Context, git gitx.Git, dir string, s Ref, op string) error {
	head, err := git.CheckedOut(ctx, dir)
	if err != nil {
		return errs.Failure(errs.CodeGit, "could not read the branch HEAD names", err)
	}
	if head != s.Ref {
		return nil
	}
	return errs.Refused(errs.CodeSiteBranchCheckedOut, fmt.Sprintf(
		"the site branch %s is checked out, so the %s changed nothing: it holds only what the site said, "+
			"and the %s moves it under you", s.Branch, op, op)).
		WithHint("switch to the branch you work on (git switch <branch>), then " + op + " again")
}

// refuseBehind refuses, with exit 3, a site branch that lacks commits of a
// remote's copy of it.
func refuseBehind(ctx context.Context, git gitx.Git, dir string, s Ref, remotes []gitx.Ref, op string) error {
	for _, r := range remotes {
		contained, err := git.IsAncestor(ctx, dir, r.OID, s.Start)
		if err != nil {
			return errs.Failure(errs.CodeGit, "could not compare "+s.Branch+" with "+r.Name, err)
		}
		if contained {
			continue
		}
		behind, err := git.IsAncestor(ctx, dir, s.Start, r.OID)
		if err != nil {
			return errs.Failure(errs.CodeGit, "could not compare "+s.Branch+" with "+r.Name, err)
		}
		return behindError(s.Branch, r.Name, behind, op)
	}
	return nil
}

// newestRemote returns the commit of the remote copy of the site branch
// that every other copy is an ancestor of, or refuses when the copies have
// diverged.
func newestRemote(ctx context.Context, git gitx.Git, dir string, s Ref, remotes []gitx.Ref, op string) (string, error) {
	newest := remotes[0]
	for _, r := range remotes[1:] {
		if r.OID == newest.OID {
			continue
		}
		ahead, err := git.IsAncestor(ctx, dir, newest.OID, r.OID)
		if err != nil {
			return "", errs.Failure(errs.CodeGit, "could not compare "+newest.Name+" with "+r.Name, err)
		}
		if ahead {
			newest = r
			continue
		}
		contained, err := git.IsAncestor(ctx, dir, r.OID, newest.OID)
		if err != nil {
			return "", errs.Failure(errs.CodeGit, "could not compare "+newest.Name+" with "+r.Name, err)
		}
		if !contained {
			return "", errs.Refused(errs.CodeSiteBranchBehind, fmt.Sprintf(
				"the team's copies of the site branch, %s and %s, have diverged, so the %s changed nothing",
				shortRef(newest.Name), shortRef(r.Name), op)).
				WithHint(fmt.Sprintf("create %s from one, merge the other into it, then %s again", s.Branch, op))
		}
	}
	return newest.OID, nil
}

// behindError is the refusal for a site branch that lacks commits of the
// remote-tracking ref remote: behind it, or diverged from it.
func behindError(branch, remoteRef string, behind bool, op string) error {
	short := shortRef(remoteRef)
	name, _, _ := strings.Cut(short, "/")
	if behind {
		return errs.Refused(errs.CodeSiteBranchBehind, fmt.Sprintf(
			"the site branch %s is behind %s, so the %s changed nothing: the team pulled since", branch, short, op)).
			WithHint(fmt.Sprintf("git fetch %s %s:%s, then %s again", name, branch, branch, op))
	}
	return errs.Refused(errs.CodeSiteBranchBehind, fmt.Sprintf(
		"the site branch %s and %s have diverged, so the %s changed nothing", branch, short, op)).
		WithHint(fmt.Sprintf("git switch %s && git merge %s (on a conflict, resolve it and commit), "+
			"then git switch back to the branch you work on and %s again", branch, short, op))
}

// shortRef is a remote-tracking ref without its refs/remotes/ prefix.
func shortRef(ref string) string {
	return strings.TrimPrefix(ref, "refs/remotes/")
}

// RefuseDirty refuses, with exit 3, an op ("pull" or "push") moving the
// site branch to tip whose merge would change a path with staged, unstaged
// or untracked changes: every path the site branch changed since it parted
// from HEAD, which is more than this op's replay when HEAD lacks earlier
// commits of the site branch. A merge that is not a fast-forward is also
// refused while anything is staged, since git does not merge over a staged
// change.
func RefuseDirty(ctx context.Context, git gitx.Git, dir, tip, op string) error {
	head := git.Head(ctx, dir)
	if head == "" {
		out, err := git.ListTree(ctx, dir, tip, true)
		if err != nil {
			return errs.Failure(errs.CodeGit, "could not list the files the "+op+" changes", err)
		}
		return RefuseDirtyPaths(ctx, git, dir, NulSplit(out), op)
	}
	upToDate, err := git.IsAncestor(ctx, dir, tip, head)
	if err != nil {
		return errs.Failure(errs.CodeGit, "could not compare HEAD with the site branch", err)
	}
	if upToDate {
		return nil
	}
	out, err := git.DiffNameOnly(ctx, dir, "", head+"..."+tip)
	if err != nil {
		return errs.Failure(errs.CodeGit, "could not list the files the "+op+" changes", err)
	}
	if err = RefuseDirtyPaths(ctx, git, dir, NulSplit(out), op); err != nil {
		return err
	}
	fastForward, err := git.IsAncestor(ctx, dir, head, tip)
	if err != nil {
		return errs.Failure(errs.CodeGit, "could not compare HEAD with the site branch", err)
	}
	if fastForward {
		return nil
	}
	staged, err := git.HasStaged(ctx, dir)
	if err != nil || !staged {
		return err
	}
	return errs.Refused(errs.CodeUncommittedChanges,
		"the "+op+" merges into local commits, and git does not merge while changes are staged, so it changed nothing").
		WithHint("commit the staged changes, or unstage them with git restore --staged, then " + op + " again")
}

// RefuseDirtyPaths refuses, with exit 3, an op ("pull" or "push") when any
// of paths has staged, unstaged or untracked changes.
func RefuseDirtyPaths(ctx context.Context, git gitx.Git, dir string, paths []string, op string) error {
	dirty, err := git.DirtyPaths(ctx, dir, paths)
	if err != nil {
		return err
	}
	return DirtyRefusal(dirty, op)
}

// DirtyRefusal is RefuseDirtyPaths for paths already known to have
// uncommitted changes: nil when there are none.
func DirtyRefusal(dirty []string, op string) error {
	if len(dirty) == 0 {
		return nil
	}
	named := dirty[:min(len(dirty), shownPaths)]
	list := strings.Join(named, ", ")
	if more := len(dirty) - len(named); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return errs.Refused(errs.CodeUncommittedChanges, fmt.Sprintf(
		"the %s would change %d files with uncommitted changes, so it changed nothing: %s", op, len(dirty), list)).
		WithHint("commit or stash them, then " + op + " again")
}

// Merge merges the site branch ref into the working branch.
func Merge(ctx context.Context, git gitx.Git, dir string, ref Ref) error {
	var err error
	if git.Head(ctx, dir) == "" {
		err = git.MergeFastForwardOnly(ctx, dir, ref.Ref)
	} else {
		err = git.Merge(ctx, dir, ref.Ref)
	}
	if err == nil {
		return nil
	}
	if _, conflicted := git.RevParse(ctx, dir, "MERGE_HEAD"); conflicted {
		return errs.Failure(errs.CodeGit,
			"the site's changes conflict with local commits; resolve the merge (git status) and commit", err)
	}
	return errs.Failure(errs.CodeGit, fmt.Sprintf(
		"could not merge %s, which holds the pulled changes; run git merge %s once git allows it",
		ref.Branch, ref.Branch), err)
}

// NulSplit splits NUL-terminated git output into its entries.
func NulSplit(out []byte) []string {
	var paths []string
	for p := range strings.SplitSeq(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}
