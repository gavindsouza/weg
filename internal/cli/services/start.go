package services

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
	svc "github.com/gavindsouza/weg/internal/services"
)

// StartOptions holds what start runs with.
type StartOptions struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Getenv  func(string) string
	Chatter func() cmdutil.Chatter

	// Services names the processes to start; empty starts them all.
	Services []string
	// NoWatch leaves the asset watcher off.
	NoWatch bool
}

const startLong = `Start the bench's services in the background.

weg writes .weg/run/process-compose.yaml from weg.toml and starts
process-compose on the unix socket .weg/run/pc.sock, never on a TCP port.
MariaDB and Redis listen on unix sockets; web, socketio, the workers, the
scheduler and the asset watcher start once the databases answer.
--no-watch leaves the watcher off. A process-compose.override.yaml in the
bench is merged over the generated file. weg waits until every
process runs, then records each process group in .weg/run/procs.json for
weg stop.

process-compose runs in a session of its own, so closing the terminal that
ran start leaves the services running. With service names, only those start,
with what they depend on. When the services already run, start starts the
ones that are stopped, or the named ones, and otherwise changes nothing.
After sync, which leaves only MariaDB and Redis running, start starts the
rest.

Progress goes to stderr; start prints nothing on stdout.

Examples:
  weg start
  weg start --no-watch   # Start without file watcher
  weg start web worker`

// NewCmdStart returns the start command. runF replaces the run, for tests
// of the arguments; nil starts the services.
func NewCmdStart(f *cmdutil.Factory, runF func(*StartOptions) error) *cobra.Command {
	opts := &StartOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv, Chatter: f.Chatter}
	cmd := &cobra.Command{
		Use:   "start [service...]",
		Short: "Start development services",
		Long:  startLong,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Services = args
			if runF != nil {
				return runF(opts)
			}
			return runStart(cmd.Context(), opts)
		},
	}
	cmd.Flags().BoolVar(&opts.NoWatch, "no-watch", false, "Disable file watcher")
	return cmd
}

func runStart(ctx context.Context, o *StartOptions) error {
	ctx, stop := cmdutil.InterruptContext(ctx)
	defer stop()
	return cmdutil.Interrupted(ctx, startServices(ctx, o))
}

func startServices(ctx context.Context, o *StartOptions) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	if err = knownServices(b, o.Services); err != nil {
		return err
	}
	w := progress(o.IO, o.Chatter)
	sb := svc.Bench{Root: b.Project.Root, Dir: b.Dir}
	st, err := svc.Start(ctx, o.Runner, sb, svc.Spec(b.Project.Root, b.Dir, b.Config), svc.StartOptions{
		Only: o.Services, Progress: w, Getenv: o.Getenv, NoWatch: o.NoWatch,
	})
	if err != nil {
		return err
	}
	if st.AlreadyRunning {
		notef(w, "The services are already running on %s; nothing was started\n", st.Socket)
		return nil
	}
	notef(w, "The services are running on %s; weg status lists them and weg stop stops them\n", st.Socket)
	return nil
}
