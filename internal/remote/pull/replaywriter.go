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

// replayWriter records a replay's commits on the export's site branch.
// Commits arrive in order, on top of the start commit the writer was made
// with. *gitx.FastImport in ref mode satisfies it.
//
// Made counts the commits streamed so far. End ends the stream and returns
// the replayed tip; Publish then moves the site branch there, and Discard
// drops the replay instead. None of them touches HEAD, the index or the
// working tree.
type replayWriter interface {
	Commit(ctx context.Context, c gitx.ReplayCommit) (made bool, err error)
	Made() int
	End(ctx context.Context) (tip string, err error)
	Publish(ctx context.Context) error
	Discard(ctx context.Context) error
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
