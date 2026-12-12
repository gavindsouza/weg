package services

import (
	"context"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
	svc "github.com/gavindsouza/weg/internal/services"
)

// StopOptions holds what stop runs with.
type StopOptions struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Chatter func() cmdutil.Chatter
}

const stopLong = `Stop the bench's services.

stop asks process-compose to bring every process down over the bench's
unix socket, then waits until the socket is gone and every process group
recorded in .weg/run/procs.json has exited. Only then does it return.

When process-compose no longer answers, stop signals the recorded groups
itself: SIGTERM, then SIGKILL after a grace period. Before each signal it
checks that the group still holds the processes weg started (same boot,
same start time), so a group number the system has since reused is never
signalled. Such a group is listed, and stop exits 1. Processes are never
picked by name or command line, so another bench is never touched.

When nothing of the bench runs, stop says so and exits 0. Progress goes to
stderr; stop prints nothing on stdout.`

// NewCmdStop returns the stop command. runF replaces the run, for tests of
// the arguments; nil stops the services.
func NewCmdStop(f *cmdutil.Factory, runF func(*StopOptions) error) *cobra.Command {
	opts := &StopOptions{IO: f.IOStreams, Runner: f.Runner, Chatter: f.Chatter}
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop development services",
		Long:  stopLong,
		Args:  cmdutil.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			return runStop(cmd.Context(), opts)
		},
	}
}

func runStop(ctx context.Context, o *StopOptions) error {
	ctx, stop := cmdutil.InterruptContext(ctx)
	defer stop()
	return cmdutil.Interrupted(ctx, stopServices(ctx, o))
}

func stopServices(ctx context.Context, o *StopOptions) error {
	p, err := env.Find(".")
	if err != nil {
		return err
	}
	w := progress(o.IO, o.Chatter)
	res, err := svc.Stop(ctx, o.Runner, svc.Bench{Root: p.Root, Dir: p.BenchDir}, svc.StopOptions{Progress: w})
	if err != nil {
		return err
	}
	reportStop(w, res)
	return nil
}

// reportStop notes what Stop did.
func reportStop(w io.Writer, res svc.StopResult) {
	switch res.Outcome {
	case svc.NotRunning:
		notef(w, "The services are not running; nothing was stopped\n")
		return
	case svc.Stopped:
	}
	if len(res.Pending) > 0 {
		notef(w, "Not started, so not signalled: %s\n", strings.Join(res.Pending, ", "))
	}
	if res.Forced {
		notef(w, "Stopped the services by signalling their recorded process groups\n")
		return
	}
	notef(w, "Stopped the services\n")
}
