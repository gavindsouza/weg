package remote

import (
	"context"
	"time"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/remote/progress"
	"github.com/gavindsouza/weg/internal/remote/push"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/run"
)

// PushOptions holds what a push runs with: the streams, the git Runner,
// the environment its credentials are resolved from, the clock, the
// chatter the output flags allow and the flag values.
type PushOptions struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Getenv  func(string) string
	Now     func() time.Time
	Chatter func() cmdutil.Chatter

	DryRun      bool
	AllowDelete bool
	Force       bool
	Output      result.Options
}

const pushLong = `Push the export's committed changes to the remote site.

What is sent: the documents HEAD changed since the site branch,
weg/site/<name>, which holds the last state the site is known to have.
Only committed changes are sent; a pushed file with uncommitted changes
refuses the push. A document is reassembled from its JSON and its sibling
files, fields the export leaves out (such as passwords) are never sent, and
a document the site already holds as it is is skipped.

The preflight runs before anything is written. Every document to update or
delete is checked against the site's current modified time; if any changed
on the site since the site branch, the push writes nothing and names them.
--force sends edits over such site changes, but never deletions. A link to
a document the site lacks, and that the push does not create, is refused the
same way. Every update carries the modified time it is based on, so Frappe
itself refuses an update over a change made after the preflight; that
document is reported as a conflict.

A deletion on the site, of a document or of child table rows, needs
--allow-delete or a confirmation in a terminal that lists what would be
deleted. Off a terminal, without the flag, the push is refused. Declined
deletions are held back and stay local changes.

Documents are written in link order and the push stops at the first one the
site refuses. The ones already written are recorded on the site branch; the
failed one and the ones not sent stay local edits, and the summary names
each. Fix what the site refused, commit, and push again: the rerun sends only
what is left. After a push the site branch records what the site now holds
and is merged into your branch.

Exit codes: 0 when everything was pushed or there was nothing to push; 1
when the site or git failed, including a push that stopped partway; 3 when
the push was refused and nothing was written, or a document changed on the
site during the push.

See docs/remote.md for the full behaviour.

Examples:
  weg remote push                  # Push committed changes
  weg remote push --dry-run        # Show what would be pushed
  weg remote push --allow-delete   # Push, deleting without asking
  weg remote push --json           # Print the result as JSON`

// NewCmdPush returns the push command. runF replaces the push itself, for
// tests of the flags; nil runs the push.
func NewCmdPush(f *cmdutil.Factory, runF func(*PushOptions) error) *cobra.Command {
	opts := &PushOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv, Now: f.Now, Chatter: f.Chatter}
	cmd := &cobra.Command{
		Use:   "push",
		Short: "Push committed changes to the remote site",
		Long:  pushLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			return runPush(cmd.Context(), opts)
		},
	}
	fl := cmd.Flags()
	fl.BoolVarP(&opts.DryRun, "dry-run", "n", false, "Show what would be pushed without writing")
	opts.addFlags(cmd)
	return cmd
}

// addFlags adds the flags push and sync share, besides --dry-run.
func (o *PushOptions) addFlags(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.BoolVar(&o.AllowDelete, "allow-delete", false, "Delete on the site without asking")
	fl.BoolVarP(&o.Force, "force", "f", false, "Send edits over site changes; never deletions")
	fl.BoolVar(&o.Output.JSON, "json", false, "Print the result as JSON")
	fl.StringVar(&o.Output.JQ, "jq", "", "Filter the JSON result with a jq expression (implies --json)")
}

func runPush(ctx context.Context, opts *PushOptions) error {
	events, warn := opts.events()
	res, err := push.Push(ctx, opts.pushOptions(events, warn))
	if res == nil {
		return err
	}
	return opts.write(events, res, res, err)
}

// events returns the Sink the engines report to, and the warning function
// the credentials Manager's notice goes to. With --json or --jq only
// warnings and failures reach stderr.
func (o *PushOptions) events() (progress.Sink, func(string)) {
	sink := newStderrSink(o.IO, o.Chatter())
	if o.Output.JSON || o.Output.JQ != "" {
		return problemsOnly{sink}, sink.warn
	}
	return sink, sink.warn
}

// pushOptions are the engine's options for these flags. A push may ask
// before it deletes only when a person can answer.
func (o *PushOptions) pushOptions(events progress.Sink, warn func(string)) push.Options {
	opts := push.Options{
		Dir: ".", DryRun: o.DryRun, AllowDelete: o.AllowDelete, Force: o.Force,
		Events: events, Runner: o.Runner, Creds: creds.ForEnv(o.Getenv, warn), Now: o.Now,
	}
	if o.IO.CanPrompt() {
		opts.Confirm = func(q string) (bool, error) { return o.IO.Confirm(q, false, "allow-delete") }
	}
	return opts
}

// write prints v, the command's data for the push result res, and then
// returns the push's error, so a push that stopped partway prints its
// summary before it exits. A push that had nothing to send says so on
// stderr.
func (o *PushOptions) write(events progress.Sink, v any, res *push.Result, pushErr error) error {
	if pushErr == nil && nothingPushed(res) {
		events.Event(progress.Event{Kind: progress.EventStep, Text: "Nothing to push"})
	}
	if err := result.Write(o.IO, v, o.Output); err != nil && pushErr == nil {
		return err
	}
	return pushErr
}

// nothingPushed reports whether res names no document at all.
func nothingPushed(res *push.Result) bool {
	return len(res.Planned)+len(res.Written)+len(res.Skipped)+
		len(res.Failed)+len(res.Unsent)+len(res.Declined) == 0
}

// problemsOnly passes on only warnings and failures, so a JSON run's
// stderr stays quiet unless something is wrong.
type problemsOnly struct{ sink progress.Sink }

// Event passes ev on when it is a warning or a failure.
func (p problemsOnly) Event(ev progress.Event) {
	if ev.Kind == progress.EventWarn || ev.Kind == progress.EventFail {
		p.sink.Event(ev)
	}
}
