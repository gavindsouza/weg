/*
Copyright © 2025 Gavin <me@gavv.in>

The writer that records a history replay's commits in the export.
*/

package pull

import (
	"context"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/history"
)

// replayWriter records a history replay's commits in an export. Commits
// arrive in order, on top of the start commit the writer was made with.
//
// Finish leaves the branch, the index and the working tree as the
// per-commit writer would, and returns the paths whose index entry or
// working tree file it may have changed: none when it failed before
// changing anything. Abort leaves them as they were before the first
// Commit.
type replayWriter interface {
	Commit(ctx context.Context, c gitx.ReplayCommit) (made bool, err error)
	Finish(ctx context.Context) (touched []string, err error)
	Abort(ctx context.Context) error
}

// writerKind picks how a history replay records its commits.
type writerKind int

const (
	// writerFastImport, the default, streams every replayed commit into git
	// fast-import and moves the branch once the whole stream is in.
	writerFastImport writerKind = 0
	// writerPerCommit writes, stages and commits each replayed commit as
	// it arrives.
	writerPerCommit writerKind = 1
)

// newReplayWriter returns the writer that replays onto the export at dir,
// starting from the commit start ("" for an unborn branch). The per-commit
// writer records the paths it writes or removes in touched as it goes; the
// fast-import writer returns them from Finish.
func (e *engine) newReplayWriter(dir, start string, touched map[string]bool) replayWriter {
	switch e.writer {
	case writerPerCommit:
		return &commitWriter{git: e.git, dir: dir, touched: touched}
	case writerFastImport:
	}
	return e.git.FastImport(dir, start)
}

// commitWriter makes one git commit per replayed commit as it arrives.
type commitWriter struct {
	git     gitx.Git
	dir     string
	touched map[string]bool
}

// Commit writes, stages and commits c at once.
func (w *commitWriter) Commit(ctx context.Context, c gitx.ReplayCommit) (bool, error) {
	return applyReplayedCommit(ctx, w.git, w.dir, c, w.touched)
}

// Finish has nothing left to do: every commit is made and every path it
// changed recorded in touched as it arrived.
func (*commitWriter) Finish(context.Context) ([]string, error) { return nil, nil }

// Abort leaves the commits made so far: the replay's restore of the export
// undoes them.
func (*commitWriter) Abort(context.Context) error { return nil }

// replayCommitOf turns a reconstructed commit into the commit a writer
// records. Every path is checked to stay inside the export before anything
// else is done.
func replayCommitOf(c history.ReconstructedCommit) (gitx.ReplayCommit, error) {
	for _, p := range c.Removed {
		if err := export.CheckExportPath(p); err != nil {
			return gitx.ReplayCommit{}, err
		}
	}
	rc := gitx.ReplayCommit{
		Author:  c.Author,
		Date:    formatGitDate(c.When),
		Message: c.Message,
		Removed: c.Removed,
		Label:   c.VersionName,
	}
	if c.FilePath == "" {
		return rc, nil
	}
	if err := export.CheckExportPath(c.FilePath); err != nil {
		return gitx.ReplayCommit{}, err
	}
	data, err := export.EncodeEntity(c.Content)
	if err != nil {
		return gitx.ReplayCommit{}, err
	}
	rc.Writes = []gitx.FileWrite{{Path: c.FilePath, Mode: gitx.ModeFile, Data: data}}
	return rc, nil
}
