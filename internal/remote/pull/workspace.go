/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package pull

import (
	"os"
	"path/filepath"

	"github.com/gavindsouza/weg/internal/remote/workspace"
)

// RefreshWorkspaceAfterPull reconciles weg_workspace/ after entity JSONs were
// rewritten from the remote site, so stale workspace copies can never be
// collapsed back over the fresher JSONs. Workspace files without local edits
// are re-expanded from the updated JSONs; files with local edits are left
// untouched (real conflicts are reported). A missing workspace is a no-op.
//
// It lives with pull rather than in a remote/workspace package because it is
// only the caller's side of the refresh: it reports the result of
// internal/workspace, which is the code that becomes remote/workspace when
// phase 4 replaces it.
//
// events receives what the refresh reports; nil discards it.
func RefreshWorkspaceAfterPull(dirName string, events Sink) {
	newEngine(events).refreshWorkspace(dirName)
}

// refreshWorkspace is RefreshWorkspaceAfterPull reporting through e.
func (e *engine) refreshWorkspace(dirName string) {
	if _, err := os.Stat(filepath.Join(dirName, workspace.WorkspaceDir)); err != nil {
		return // no workspace in this clone
	}

	res, err := workspace.RefreshFromSource(dirName)
	if err != nil {
		e.warn("Workspace refresh failed: %v", err)
		return
	}

	if len(res.Refreshed) > 0 {
		e.step("  Refreshed %d workspace files from synced JSONs", len(res.Refreshed))
	}
	for _, f := range res.Conflicts {
		e.warn("Workspace conflict (local edits vs synced JSON): %s", f)
	}
	for _, msg := range res.Errors {
		e.warn("Workspace refresh error: %s", msg)
	}
}
