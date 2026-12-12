package env

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/run"
)

// SyncOptions holds what sync runs with.
type SyncOptions struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Chatter func() cmdutil.Chatter

	DryRun bool
	Update bool
	// AllowVersionChange lets sync change the bench's Frappe major.
	AllowVersionChange bool
	Output             result.Options
}

// SyncResult is what sync prints; its JSON form is the --json output.
type SyncResult struct {
	Plan    env.Plan `json:"plan"`
	Applied bool     `json:"applied"`
}

// RenderText prints the plan, and nothing for a plan with nothing in it.
func (r SyncResult) RenderText(w io.Writer, color bool) error {
	return r.Plan.RenderText(w, color)
}

const syncLong = `Make the bench on disk match weg.toml.

sync reads weg.toml and what weg recorded in .weg/state.json, works out
what differs and prints that plan on stdout: the apps to install, the sites
to create and the other steps with the reason for each. It then carries the
steps out, in order, with progress on stderr. A second sync right after a
successful one plans nothing and prints nothing.

sync never drops anything. A site or an app that weg created and weg.toml
no longer lists stays; the plan names it and the command that drops it.

--dry-run prints the plan and changes nothing. --update also pulls every
app's branch and migrates the sites whose code moved; it replaces the old
weg update. --json prints {"plan": ..., "applied": ...}; --jq filters it.

When weg.toml asks for another Frappe major than the bench was built for,
sync prints the version change plan. Without --allow-version-change it
changes nothing and exits 3. With it, sync first checks that the change
can run (clean apps, the target branches, disk, toolchain, locks) and
exits 3 listing what stops it. --dry-run --allow-version-change runs those
checks, which fetch each app's target branch without switching to it, and
changes nothing else. See docs/version-change.md.

Examples:
  weg sync --dry-run
  weg sync
  weg sync --update
  weg sync --json --dry-run
  weg sync --dry-run --allow-version-change`

// NewCmdSync returns the sync command. runF replaces the run, for tests of
// the flags; nil reconciles the bench.
func NewCmdSync(f *cmdutil.Factory, runF func(*SyncOptions) error) *cobra.Command {
	opts := &SyncOptions{IO: f.IOStreams, Runner: f.Runner, Chatter: f.Chatter}
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Make the bench match weg.toml",
		Long:  syncLong,
		Args:  cmdutil.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			asJSON := opts.Output.JSON || opts.Output.JQ != ""
			return cmdutil.JSONError(cmd, opts.IO, asJSON, runSync(cmd.Context(), opts))
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&opts.DryRun, "dry-run", false, "Print the plan and change nothing")
	fl.BoolVar(&opts.Update, "update", false, "Also pull the apps' branches and migrate the sites whose code moved")
	fl.BoolVar(&opts.AllowVersionChange, "allow-version-change", false,
		"Change the bench's Frappe version when weg.toml asks for another one")
	fl.BoolVar(&opts.Output.JSON, "json", false, "Print the plan as JSON")
	fl.StringVar(&opts.Output.JQ, "jq", "", "Filter the JSON plan with a jq expression (implies --json)")
	return cmd
}

func runSync(ctx context.Context, o *SyncOptions) error {
	ctx, stop := cmdutil.InterruptContext(ctx)
	defer stop()
	return cmdutil.Interrupted(ctx, syncBench(ctx, o))
}

func syncBench(ctx context.Context, o *SyncOptions) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	return reconcile(ctx, o, b)
}

// reconcile computes the plan for b and prints it, then applies it unless
// o asks for a dry run. sync and add share it.
func reconcile(ctx context.Context, o *SyncOptions, b env.Bench) error {
	st, err := state.Load(b.Dir)
	if err != nil {
		return err
	}
	compute := env.Compute
	if o.Update {
		compute = env.ComputeUpdate
	}
	plan, err := compute(ctx, o.Runner, b, st)
	if err != nil {
		return err
	}
	res := SyncResult{Plan: plan}
	w := progress(o.IO, o.Chatter)
	switch {
	case plan.VersionChange != nil:
		return changeVersion(ctx, o, b, res)
	case o.DryRun:
		notef(w, "Dry run: nothing applied\n")
		return result.Write(o.IO, res, o.Output)
	case plan.Empty():
		notef(w, "Environment is up to date\n")
		return result.Write(o.IO, res, o.Output)
	}
	return applyPlan(ctx, o, b, res)
}

// codeVersionChangeUnavailable is the failure of a version change whose
// preflight passed, in a build that cannot run the change's steps yet.
const codeVersionChangeUnavailable = "version_change_unavailable"

// changeVersion prints the version change plan, then refuses it without
// --allow-version-change. With the flag it runs the preflight, which
// refuses on any failed check before anything moves.
func changeVersion(ctx context.Context, o *SyncOptions, b env.Bench, res SyncResult) error {
	if err := result.Write(o.IO, res, o.Output); err != nil {
		return err
	}
	w := progress(o.IO, o.Chatter)
	vc := res.Plan.VersionChange
	if !o.AllowVersionChange {
		if o.DryRun {
			notef(w, "Dry run: nothing applied; the change needs --allow-version-change\n")
			return nil
		}
		return errs.Refused(errs.CodeNeedsConfirmation, fmt.Sprintf(
			"changing Frappe from %s to %s cannot be undone by sync; "+
				"rerun with --allow-version-change (see docs/version-change.md)", vc.From, vc.To))
	}
	from, err := compat.Resolve(vc.From)
	if err != nil {
		return err
	}
	notef(w, "Checking that the change from Frappe v%s to v%s can run\n", vc.From, vc.To)
	rep, err := env.Preflight(ctx, o.Runner, b, from, b.Profile)
	for _, warning := range rep.Warnings {
		_, _ = fmt.Fprintf(o.IO.ErrOut, "warning: %s\n", warning)
	}
	if err != nil {
		return err
	}
	if o.DryRun {
		notef(w, "Dry run: the preflight passed; nothing applied\n")
		return nil
	}
	return errs.Failure(codeVersionChangeUnavailable,
		"the preflight passed, but this weg build cannot run a Frappe version change's steps; nothing was changed", nil)
}

// applyPlan carries the plan out. A person sees the plan before the steps
// run; JSON consumers get one object once they have.
func applyPlan(ctx context.Context, o *SyncOptions, b env.Bench, res SyncResult) error {
	asJSON := o.Output.JSON || o.Output.JQ != ""
	if !asJSON {
		if err := result.Write(o.IO, res, o.Output); err != nil {
			return err
		}
	}
	w := progress(o.IO, o.Chatter)
	if err := env.Apply(ctx, o.Runner, b, res.Plan, env.ApplyOptions{Progress: w}); err != nil {
		return err
	}
	notef(w, "Environment is up to date\n")
	if !asJSON {
		return nil
	}
	res.Applied = true
	return result.Write(o.IO, res, o.Output)
}
