package services

import (
	"context"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
	svc "github.com/gavindsouza/weg/internal/services"
)

// RestartOptions holds what restart runs with.
type RestartOptions struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Getenv  func(string) string
	Chatter func() cmdutil.Chatter

	// Services names the processes to restart; empty restarts the bench.
	Services []string
	// NoWatch leaves the asset watcher off when the bench starts again.
	NoWatch bool
}

const restartLong = `Restart the bench's services.

With service names, restart stops and starts only those over the running
process-compose's socket; the databases and every other process keep
running. Without names it runs weg stop, then weg start, which also picks
up a changed weg.toml; --no-watch then leaves the asset watcher off.

Progress goes to stderr; restart prints nothing on stdout.

Examples:
  weg restart
  weg restart --no-watch   # Restart without file watcher
  weg restart web worker`

// NewCmdRestart returns the restart command. runF replaces the run, for
// tests of the arguments; nil restarts the services.
func NewCmdRestart(f *cmdutil.Factory, runF func(*RestartOptions) error) *cobra.Command {
	opts := &RestartOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv, Chatter: f.Chatter}
	cmd := &cobra.Command{
		Use:   "restart [service...]",
		Short: "Restart development services",
		Long:  restartLong,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Services = args
			if runF != nil {
				return runF(opts)
			}
			return runRestart(cmd.Context(), opts)
		},
	}
	cmd.Flags().BoolVar(&opts.NoWatch, "no-watch", false, "Disable file watcher")
	return cmd
}

func runRestart(ctx context.Context, o *RestartOptions) error {
	ctx, stop := cmdutil.InterruptContext(ctx)
	defer stop()
	return cmdutil.Interrupted(ctx, restartServices(ctx, o))
}

func restartServices(ctx context.Context, o *RestartOptions) error {
	eb, err := env.Open(".")
	if err != nil {
		return err
	}
	if err = knownServices(eb, o.Services); err != nil {
		return err
	}
	w := progress(o.IO, o.Chatter)
	b := svc.Bench{Root: eb.Project.Root, Dir: eb.Dir}
	if len(o.Services) > 0 {
		if err = svc.StopProcesses(ctx, o.Runner, b, o.Services); err != nil {
			return err
		}
		if err = svc.StartProcesses(ctx, o.Runner, b, o.Services); err != nil {
			return err
		}
		notef(w, "Restarted %s\n", strings.Join(o.Services, ", "))
		return nil
	}
	res, err := svc.Stop(ctx, o.Runner, b, svc.StopOptions{Progress: w})
	if err != nil {
		return err
	}
	reportStop(w, res)
	st, err := svc.Start(ctx, o.Runner, b, svc.Spec(eb.Project.Root, eb.Dir, eb.Config), svc.StartOptions{
		Progress: w, Getenv: o.Getenv, NoWatch: o.NoWatch,
	})
	if err != nil {
		return err
	}
	notef(w, "The services are running on %s\n", st.Socket)
	return nil
}
