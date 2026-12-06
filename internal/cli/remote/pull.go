package remote

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/remote/pull"
	"github.com/gavindsouza/weg/internal/run"
)

// PullOptions holds what a pull runs with: the streams, the git Runner,
// the environment its credentials are resolved from, the chatter the
// output flags allow and the flag values.
type PullOptions struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Getenv  func(string) string
	Chatter func() cmdutil.Chatter

	DryRun    bool
	Message   string
	NoHistory bool
}

// NewCmdPull returns the pull command. runF replaces the pull itself, for
// tests of the flags; nil runs the pull.
func NewCmdPull(f *cmdutil.Factory, runF func(*PullOptions) error) *cobra.Command {
	opts := &PullOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv, Chatter: f.Chatter}
	cmd := &cobra.Command{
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
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			return runPull(cmd, opts)
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&opts.DryRun, "dry-run", false, "Preview changes without applying")
	fl.StringVarP(&opts.Message, "message", "m", "", "Commit message for a snapshot pull (implies --no-history)")
	fl.BoolVar(&opts.NoHistory, "no-history", false, "Skip version history (single snapshot commit)")
	return cmd
}

func runPull(cmd *cobra.Command, opts *PullOptions) error {
	sink := newStderrSink(opts.IO, opts.Chatter())
	plan, err := pull.Pull(cmd.Context(), pull.PullOptions{
		DryRun:    opts.DryRun,
		Message:   opts.Message,
		NoHistory: opts.NoHistory,
		Events:    sink,
		Runner:    opts.Runner,
		Creds:     creds.ForEnv(opts.Getenv, sink.warn),
	})
	if err != nil || plan == nil {
		return err
	}
	return writePlan(opts.IO.Out, plan)
}

// writePlan writes a dry-run pull's plan, the command's data, to w in the
// format the legacy command printed. Unlike that command it writes the plan
// under -q too, since the plan is data, not progress.
func writePlan(w io.Writer, plan *pull.DryRun) error {
	var b strings.Builder
	fmt.Fprintf(&b, "\nDry run - would update %d entities:\n", len(plan.Entities))
	for _, e := range plan.Entities {
		fmt.Fprintf(&b, "  %s: %s\n", e.Type, e.Name)
	}
	if len(plan.Removals) > 0 {
		fmt.Fprintf(&b, "\nWould remove %d files the site no longer has:\n", len(plan.Removals))
		for _, r := range plan.Removals {
			fmt.Fprintf(&b, "  - %s (%s)\n", r.Path, r.Reason)
		}
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("write the plan: %w", err)
	}
	return nil
}
