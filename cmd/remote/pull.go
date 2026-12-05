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

By default, pull reconstructs the site's version history since the last sync:
it fetches the Version records newer than the recorded last_sync and replays
them as individual, authored git commits (the same style as clone), so
'git log' and 'git blame' stay meaningful. Each replayed commit holds the whole
document: replay starts from the committed file, and a document's last change
in the window is committed as the site has it now. Custom Field and Property
Setter changes update their row in the per-DocType file, and a document
created in the window is added in a commit by its creator. Any current-state
changes that have no Version record land in a final "chore(sync): reconcile"
commit, so nothing is dropped.

Frappe writes no Version on delete, so deletions are replayed from the site's
Deleted Document rows: each deletion of a document the export holds becomes a
commit by the user who deleted it, removing its file (or its row from the
per-DocType Custom Field / Property Setter file).

A list can come back short, so a committed file (or a Custom Field /
Property Setter row) the fetch does not produce goes only when the site,
asked for that record by name, confirms it:
  - it answers 404 (not found), and the file held what the site had: the
    site recorded the deletion in a Deleted Document row inside the window
    (it goes in a commit by who deleted it, dated when), or the push
    baseline (.weg/last_push_commit) shows the file has no local work (it
    goes in the reconcile commit). Without a baseline (a CI checkout) and
    with no deletion recorded in the window, the file may be local work not
    pushed yet, so it stays, with a warning;
  - the fetch exports the record at another path and the site's copy places
    it there (a module move): the old file goes in the reconcile commit;
  - the site returns the record but would not export it (a DocType that is
    no longer custom, a Report or Print Format made standard, a
    system-generated Custom Field): it goes in the reconcile commit.
Anything else keeps the file, with a warning: any other answer (403, 429,
5xx, a timeout), a record the site still has and would export, a move it
does not confirm. A Deleted Document row is replayed only when the site
confirms its record is gone (or exports it again), so a document restored
since is never removed. Files with local work not yet pushed always stay,
nothing goes when a DocType's module could not be read, in modules marked
sync = false only deletions recorded in the window remove files, and files
of entity types disabled in [sync.entities] are never removed. A snapshot
pull (--no-history) removes the same files, all in its one commit.

Frappe records times as wall-clock time in the site's time zone (System
Settings, or Asia/Kolkata when unset), so commits carry that zone's UTC offset.
If System Settings cannot be read (the API user needs read access on it), pull
stops before replaying anything and exits non-zero, leaving last_sync as it
was: the version window cannot be placed without the zone.

If the version history cannot be fetched, pull still commits the current state
as a single snapshot so the working tree is usable, prints warnings tagged
"history-fallback:" and exits non-zero, so scheduled jobs notice that the
window was recorded without per-change history. If the replay fails or is
interrupted (Ctrl-C), pull restores the export to the commit it started from,
keeping no replayed commits and leaving last_sync as it was, so a rerun
replays the same window cleanly.

Pass --no-history for the fast path: a single snapshot commit of the current
state (the pre-history behavior).

This command:
  1. Connects to the remote site
  2. Fetches all enabled entity types
  3. Replays version history since last_sync as per-document commits
     (or a single snapshot commit with --no-history)
  4. Updates last_sync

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
