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
// *gitx.FastImport satisfies it.
//
// Finish moves the branch to the last commit and brings the index and the
// working tree to it, and returns the paths whose index entry or working
// tree file it may have changed: none when it failed before changing
// anything. Abort leaves them as they were before the first Commit.
type replayWriter interface {
	Commit(ctx context.Context, c gitx.ReplayCommit) (made bool, err error)
	Finish(ctx context.Context) (touched []string, err error)
	Abort(ctx context.Context) error
}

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
