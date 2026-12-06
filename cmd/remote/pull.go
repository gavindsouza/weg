/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package remote

import (
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/gavindsouza/weg/internal/remote/pull"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/spf13/cobra"
)

var pullCmd = &cobra.Command{
	Use:   "pull",
	Short: "Pull changes from the remote site",
	Long: `Fetch changes from the remote site and update local files.

By default, pull replays the site's version history since the last pull as
git commits, each holding the whole document, followed by a reconcile commit
for what no Version explains. The commits are written to the site branch,
weg/site/<name>, and that branch is then merged into the branch you work on:
a fast-forward, a merge commit, or git's conflict state when you and the site
changed the same file.

Pull exits 3 and changes nothing when a file it would change has uncommitted
changes, or anything is staged and the pull must merge into local commits
(uncommitted_changes), when the site branch is behind the team's git
remote (site_branch_behind), when an export made before the site branch has
a push baseline that cannot start it (unknown_push_baseline), or when [scope]
modules names a module the site does not have (unknown_module). Ctrl-C
leaves the export unchanged.

A 404 removes a file only when the same API user can list the document's
DocType; otherwise the file stays and a warning says why.

Pass --no-history for the fast path: a single snapshot commit of the current
state.

See docs/remote.md for the full behaviour.

This command:
  1. Connects to the remote site
  2. Fetches the enabled entity types in scope
  3. Replays version history since last_sync as per-document commits
     (or a single snapshot commit with --no-history)
  4. Merges the site branch into your branch and updates last_sync

Examples:
  weg remote pull                    # Pull, reconstructing history since last sync
  weg remote pull --no-history       # Pull as a single snapshot commit
  weg remote pull -m "Update scripts" # Snapshot pull with a custom message (implies --no-history)
  weg remote pull --dry-run          # Preview changes without applying`,
	RunE: runPull,
}

var (
	pullDryRun    bool
	pullMessage   string
	pullNoHistory bool
)

func init() {
	pullCmd.Flags().BoolVar(&pullDryRun, "dry-run", false, "Preview changes without applying")
	pullCmd.Flags().StringVarP(&pullMessage, "message", "m", "", "Commit message for a snapshot pull (implies --no-history)")
	pullCmd.Flags().BoolVar(&pullNoHistory, "no-history", false, "Skip version history (single snapshot commit)")
}

func runPull(cobraCmd *cobra.Command, args []string) error {
	plan, err := pull.Pull(cobraCmd.Context(), pull.PullOptions{
		DryRun:    pullDryRun,
		Message:   pullMessage,
		NoHistory: pullNoHistory,
		Events:    newStderrSink(iostreams.System()),
		Runner:    run.Exec{},
	})
	if err != nil || plan == nil {
		return err
	}
	// The dry-run plan is the command's data, so it goes to stdout.
	output.Printf("\nDry run - would update %d entities:", len(plan.Entities))
	for _, e := range plan.Entities {
		output.Printf("  %s: %s", e.Type, e.Name)
	}
	if len(plan.Removals) > 0 {
		output.Printf("\nWould remove %d files the site no longer has:", len(plan.Removals))
		for _, r := range plan.Removals {
			output.Printf("  - %s (%s)", r.Path, r.Reason)
		}
	}
	return nil
}
