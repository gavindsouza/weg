package remote

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/history"
	"github.com/gavindsouza/weg/internal/remote/pull"
	"github.com/gavindsouza/weg/internal/remote/push"
)

// shownPaths is how many paths a sync refusal names.
const shownPaths = 10

// SyncOptions holds what a sync runs with: the same as a push.
type SyncOptions struct{ PushOptions }

// SyncResult is what a sync did, or would do: the pull's plan on a dry
// run, and the push's result.
type SyncResult struct {
	Pull *PullPlan    `json:"pull,omitempty"`
	Push *push.Result `json:"push"`
}

// RenderText writes the pull's plan in pull's format, then the push's
// lines.
func (r SyncResult) RenderText(w io.Writer, color bool) error {
	if r.Pull != nil {
		if err := r.Pull.RenderText(w, color); err != nil {
			return err
		}
	}
	if r.Push == nil {
		return nil
	}
	return r.Push.RenderText(w, color)
}

const syncLong = `Pull the site's changes, then push your committed changes to it.

Sync is weg remote pull followed by weg remote push, with one check before
either starts: it stops rather than overwrite uncommitted edits. When any
export file (a document's JSON or sibling file, .weg/site.toml or
modules.txt) has uncommitted changes, sync refuses and changes nothing;
commit the edits first. A push that would delete on the site needs
--allow-delete or a confirmation in a terminal, and off a terminal without
the flag sync refuses before it pulls.

The pull merges the site branch into your branch; the push then sends what
HEAD changed since the site branch, as weg remote push does, with the same
preflight, deletion and partial failure rules.

--dry-run prints what the pull would change and what the push would send
now, and changes nothing.

Exit codes are those of pull and push: 0 when done, 1 when the site or git
failed, 3 when refused with nothing changed.

See docs/remote.md for the full behaviour.

Examples:
  weg remote sync              # Pull, then push committed changes
  weg remote sync --dry-run    # Show what sync would do`

// NewCmdSync returns the sync command. runF replaces the sync itself, for
// tests of the flags; nil runs the sync.
func NewCmdSync(f *cmdutil.Factory, runF func(*SyncOptions) error) *cobra.Command {
	opts := &SyncOptions{PushOptions{
		IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv, Now: f.Now, Chatter: f.Chatter,
	}}
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Pull from the remote site, then push committed changes",
		Long:  syncLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			return runSync(cmd.Context(), opts)
		},
	}
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, "Show what sync would do without changing anything")
	opts.addFlags(cmd)
	return cmd
}

func runSync(ctx context.Context, opts *SyncOptions) error {
	events, warn := opts.events()
	if err := opts.checkLocal(ctx); err != nil {
		return err
	}
	pushOpts := opts.pushOptions(events, warn)
	pulled, err := pull.Pull(ctx, pull.PullOptions{
		DryRun: opts.DryRun, Events: events, Runner: opts.Runner, Creds: pushOpts.Creds,
	})
	if err != nil {
		return err
	}
	res, err := push.Push(ctx, pushOpts)
	if res == nil {
		return err
	}
	out := SyncResult{Push: res}
	if opts.DryRun {
		out.Pull = newPullPlan(pulled)
	}
	return opts.write(events, out, res, err)
}

// checkLocal refuses, with exit 3, a sync the export itself stops, before
// the pull changes anything: uncommitted edits to any export file, what
// stops a push locally, and a deletion nobody can confirm. The site
// branch may still be behind HEAD here, since the pull merges it first.
func (o *SyncOptions) checkLocal(ctx context.Context) error {
	plan, err := push.Load(ctx, push.LoadOptions{Dir: ".", Runner: o.Runner})
	if err != nil {
		return err
	}
	dirty, err := gitx.New(o.Runner).DirtyPaths(ctx, plan.Dir, []string{"."})
	if err != nil {
		return err
	}
	if edited := exportFiles(dirty); len(edited) > 0 {
		return errs.Refused(errs.CodeUncommittedChanges, fmt.Sprintf(
			"sync stops rather than overwrite uncommitted edits, so it changed nothing: %s", listPaths(edited))).
			WithHint("commit the edits, then sync again")
	}
	if err = plan.CheckLocal(); err != nil {
		return err
	}
	if n := len(plan.Deletions()); n > 0 && !o.DryRun && !o.AllowDelete && !o.IO.CanPrompt() {
		return errs.Refused(errs.CodeNeedsConfirmation, fmt.Sprintf(
			"the sync would push %s that delete on %s, so it changed nothing; pass --allow-delete",
			changes(n), plan.Config.Site.URL)).
			WithHint("run the sync in a terminal to confirm, or pass --allow-delete")
	}
	return nil
}

// exportFiles returns the paths that are export files: a document's JSON
// or sibling file, the site config or modules.txt.
func exportFiles(paths []string) []string {
	var out []string
	for _, p := range paths {
		_, entity := history.EntityTypeOfPath(p)
		_, sibling := export.EntityOfSibling(p)
		if entity || sibling || p == ".weg/site.toml" || p == "modules.txt" {
			out = append(out, p)
		}
	}
	return out
}

// listPaths lists up to shownPaths paths, and how many more there are.
func listPaths(paths []string) string {
	list := strings.Join(paths[:min(len(paths), shownPaths)], ", ")
	if more := len(paths) - shownPaths; more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return list
}

func changes(n int) string {
	if n == 1 {
		return "1 change"
	}
	return fmt.Sprintf("%d changes", n)
}

// PullPlan is what a dry-run pull would change.
type PullPlan struct {
	Entities []PlannedEntity  `json:"entities"`
	Removals []PlannedRemoval `json:"removals"`
}

// PlannedEntity is a document a pull would write.
type PlannedEntity struct {
	Type string `json:"type"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// PlannedRemoval is a file a pull would remove, and why.
type PlannedRemoval struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

func newPullPlan(plan *pull.DryRun) *PullPlan {
	out := &PullPlan{Entities: []PlannedEntity{}, Removals: []PlannedRemoval{}}
	if plan == nil {
		return out
	}
	for _, e := range plan.Entities {
		out.Entities = append(out.Entities, PlannedEntity{Type: string(e.Type), Name: e.Name, Path: e.FilePath})
	}
	for _, r := range plan.Removals {
		out.Removals = append(out.Removals, PlannedRemoval{Path: r.Path, Reason: r.Reason})
	}
	return out
}

// RenderText writes the plan in the format the legacy pull printed.
func (p *PullPlan) RenderText(w io.Writer, _ bool) error {
	var b strings.Builder
	fmt.Fprintf(&b, "\nDry run - would update %d entities:\n", len(p.Entities))
	for _, e := range p.Entities {
		fmt.Fprintf(&b, "  %s: %s\n", e.Type, e.Name)
	}
	if len(p.Removals) > 0 {
		fmt.Fprintf(&b, "\nWould remove %d files the site no longer has:\n", len(p.Removals))
		for _, r := range p.Removals {
			fmt.Fprintf(&b, "  - %s (%s)\n", r.Path, r.Reason)
		}
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("write the plan: %w", err)
	}
	return nil
}
