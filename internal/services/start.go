package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/compose"
	"github.com/gavindsouza/weg/internal/files/procs"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
)

const (
	// defaultReadyTimeout bounds the wait for every process to run.
	defaultReadyTimeout = 120 * time.Second
	// pollInterval spaces the process list requests while waiting.
	pollInterval = 250 * time.Millisecond
	// outputTail is how many lines of the launcher's output a failure shows.
	outputTail = 20
)

// Bench names the bench whose services are driven.
type Bench struct {
	// Root is the project root, which holds .weg/run: the record, the
	// socket, the generated compose file and the logs. Empty means Dir.
	Root string
	// Dir is the bench directory, where devbox.json lives and the
	// launcher runs.
	Dir string
}

// root returns the project root, Dir when Root is empty.
func (b Bench) root() string {
	if b.Root == "" {
		return b.Dir
	}
	return b.Root
}

// abs returns the absolute project root and bench directory.
func (b Bench) abs() (root, dir string, err error) {
	if root, err = filepath.Abs(b.root()); err != nil {
		return "", "", errs.Failure(errs.CodeFailure, "resolve the project directory", err)
	}
	if dir, err = filepath.Abs(b.Dir); err != nil {
		return "", "", errs.Failure(errs.CodeFailure, "resolve the bench directory", err)
	}
	return root, dir, nil
}

// StartOptions tunes Start.
type StartOptions struct {
	// Only names the processes to start, with what they depend on; empty
	// starts every process.
	Only []string
	// Progress receives one line per step; nil discards them.
	Progress io.Writer
	// ReadyTimeout bounds the wait for the processes; zero means 120 s.
	ReadyTimeout time.Duration
	// Getenv reads variables for the socket fallback; nil means
	// os.Getenv.
	Getenv func(string) string
	// NoWatch leaves the asset watcher off: a new launcher gets it
	// disabled, and a running one is not asked to start it.
	NoWatch bool
}

// Status is what runs for a bench.
type Status struct {
	// AlreadyRunning is set when Start found the services up and started
	// nothing.
	AlreadyRunning bool   `json:"already_running,omitempty"`
	Running        bool   `json:"running"`
	Socket         string `json:"socket,omitempty"`
	Processes      []Proc `json:"processes"`
}

// Start writes spec as the bench's compose file and starts process-compose
// on it, unless it already answers on the bench's socket; then it starts
// only the processes of opts.Only that are not running. A new launcher
// leads a session of its own, so it outlives weg and the terminal, and a
// Ctrl-C typed at weg never reaches it. The bench's
// process-compose.override.yaml, when it exists, is merged over the
// generated file. Start records the launcher before waiting, then waits
// until every process runs or has completed, and records each child's
// group. It refuses to launch while a group the record holds still runs
// as the one weg started, such as the processes a killed process-compose
// left behind: replacing the record would lose the only handle stop has
// on them.
func Start(ctx context.Context, r run.Runner, b Bench, spec compose.Config, opts StartOptions) (Status, error) {
	c, err := prepare(ctx, r, b, spec, opts)
	if err != nil {
		return Status{}, err
	}
	if answers(ctx, c.sock) {
		return c.join(ctx, opts.Only, opts.NoWatch)
	}
	if err = c.checkVersion(ctx); err != nil {
		return Status{}, err
	}
	launcher, err := c.launchRecorded(ctx, opts)
	if err != nil {
		return Status{}, err
	}
	exited := make(chan error, 1)
	go func() { exited <- launcher.Wait() }()
	timeout := opts.ReadyTimeout
	if timeout == 0 {
		timeout = defaultReadyTimeout
	}
	ps, err := c.waitReady(ctx, exited, timeout, nil)
	if err != nil {
		return Status{}, err
	}
	if err = recordChildren(c.root, ps); err != nil {
		return Status{}, err
	}
	return Status{Running: true, Socket: c.sock, Processes: ps}, nil
}

// prepare writes the bench's compose file and returns a client on the
// socket its daemon answers on, or will.
func prepare(ctx context.Context, r run.Runner, b Bench, spec compose.Config, opts StartOptions) (*client, error) {
	root, dir, err := b.abs()
	if err != nil {
		return nil, err
	}
	l := Paths(root, dir)
	if err = fsutil.MkdirAll(l.Logs); err != nil {
		return nil, errs.Failure(errs.CodeFailure, "create the services directory", err)
	}
	if err = compose.Write(l.Compose, spec); err != nil {
		return nil, err
	}
	sock, err := startSocket(ctx, root, opts)
	if err != nil {
		return nil, err
	}
	return newClient(r, root, dir, sock), nil
}

// startSocket returns the socket a running daemon of the project at root
// answers on, as recorded, or else the socket a new one should use.
func startSocket(ctx context.Context, root string, opts StartOptions) (string, error) {
	rec, found, err := procs.Load(root)
	if err != nil {
		return "", err
	}
	if found && rec.Socket != "" && answers(ctx, rec.Socket) {
		return rec.Socket, nil
	}
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	return SocketPath(root, getenv)
}

// join handles a daemon that already answers: it starts the processes of
// only, or every process when only is empty, that are not running and
// refreshes the record. A daemon sync started for MariaDB and Redis alone
// has the other processes disabled until then. With noWatch and no names,
// the asset watcher is left as it is.
func (c *client) join(ctx context.Context, only []string, noWatch bool) (Status, error) {
	ps, err := c.list(ctx)
	if err != nil {
		return Status{}, err
	}
	stopped, pending := joinSplit(ps, only, noWatch)
	if len(stopped) > 0 {
		if err = c.startProcs(ctx, stopped); err != nil {
			return Status{}, err
		}
	}
	// A running process with no pid yet is waited for too, so the record
	// holds its group.
	if wait := slices.Concat(stopped, pending); len(wait) > 0 {
		if ps, err = c.waitReady(ctx, nil, defaultReadyTimeout, wait); err != nil {
			return Status{}, err
		}
	}
	if err = recordChildren(c.root, ps); err != nil {
		return Status{}, err
	}
	return Status{AlreadyRunning: len(stopped) == 0, Running: true, Socket: c.sock, Processes: ps}, nil
}

// joinSplit names the processes join starts: those of only, or every one
// when only is empty, that are not running, leaving the asset watcher off
// with noWatch and no names. It also names each process listed as running
// with no pid yet.
func joinSplit(ps []Proc, only []string, noWatch bool) (stopped, pending []string) {
	for _, p := range ps {
		if p.Status == StateRunning && p.Pid <= 0 {
			pending = append(pending, p.Name)
		}
		if len(only) == 0 && noWatch && p.Name == procWatch {
			continue
		}
		if (len(only) == 0 || slices.Contains(only, p.Name)) && p.Status != StateRunning {
			stopped = append(stopped, p.Name)
		}
	}
	return stopped, pending
}

// launchRecorded launches process-compose and records it as the bench's
// launcher, holding the record's lock from the check to the write. It
// refuses while a group the record holds is alive and passes the pid-reuse
// guard: a killed daemon's orphans, or the launcher of a start that runs
// at the same time. A group that fails the guard is not this bench's, and
// one with no members is gone; either is dropped with the old record.
func (c *client) launchRecorded(ctx context.Context, opts StartOptions) (run.Process, error) {
	var launcher run.Process
	err := procs.Update(c.root, func(rec *procs.Record) error {
		if live := liveGroups(rec); len(live) > 0 {
			return errs.Failure(errs.CodeFailure, fmt.Sprintf(
				"process-compose does not answer on %s, but these processes this bench started still run: %s; "+
					"weg stop stops them, then weg start starts the bench again",
				c.sock, strings.Join(live, ", ")), nil)
		}
		progressf(opts.Progress, "Starting process-compose on %s\n", c.sock)
		p, err := c.launch(ctx, opts)
		if err != nil {
			return err
		}
		launcher = p
		*rec = launcherRecord(c.sock, p.Pid())
		return nil
	})
	if err != nil {
		return nil, err
	}
	return launcher, nil
}

// liveGroups names each group of rec that has members and passes the
// pid-reuse guard, with its number.
func liveGroups(rec *procs.Record) []string {
	var live []string
	for _, g := range recordedGroups(rec) {
		if groupAlive(g.Pid) && verify(g.Group, rec.BootID).kind == verdictOK {
			live = append(live, fmt.Sprintf("%s (process group %d)", g.name, g.Pid))
		}
	}
	return live
}

// launch starts process-compose up in a new session with its output in
// the bench's run directory. The context passed on is never cancelled: the
// daemon outlives this call.
func (c *client) launch(ctx context.Context, opts StartOptions) (run.Process, error) {
	l := Paths(c.root, c.bench)
	files, err := composeFiles(l, opts)
	if err != nil {
		return nil, err
	}
	out, err := fsutil.OpenAppend(l.Output)
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "open the launcher output", err)
	}
	// The order is ADR 0016's: up -t=false -U -u <sock> -f <file>.
	rest := slices.Concat(files, []string{"--ordered-shutdown"}, opts.Only)
	cmd := c.cmd(pcArgv(c.sock, []string{"up", "-t=false"}, rest...))
	cmd.Stdout, cmd.Stderr, cmd.Session = out, out, true
	p, err := c.r.Start(context.WithoutCancel(ctx), cmd)
	// The child holds its own copy of the file.
	if cerr := out.Close(); cerr != nil && err == nil {
		err = errs.Failure(errs.CodeFailure, "close the launcher output", cerr)
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

// composeFiles returns the -f arguments of a launch: the generated file,
// then the bench's override file when it exists, then, for NoWatch, a file
// that disables the watcher. A later file is merged over the earlier ones.
func composeFiles(l Layout, opts StartOptions) ([]string, error) {
	files := []string{"-f", l.Compose}
	switch _, err := os.Stat(l.Override); {
	case err == nil:
		progressf(opts.Progress, "Merging %s\n", l.Override)
		files = append(files, "-f", l.Override)
	case !errors.Is(err, fs.ErrNotExist):
		return nil, errs.Failure(errs.CodeFailure, "read "+l.Override, err)
	}
	if opts.NoWatch {
		if err := compose.WriteDisabled(l.NoWatch, procWatch); err != nil {
			return nil, err
		}
		files = append(files, "-f", l.NoWatch)
	}
	return files, nil
}

// waitReady polls the process list until every process listed in names,
// or every process when names is empty, runs, has completed or is
// disabled. It fails when exited reports the launcher gone, on timeout and
// when ctx ends. A nil exited never fires.
func (c *client) waitReady(
	ctx context.Context, exited <-chan error, timeout time.Duration, names []string,
) ([]Proc, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	var last []Proc
	for {
		if ps, err := c.list(ctx); err == nil {
			last = ps
			if ready(ps, names) {
				return ps, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, errs.Failure(errs.CodeFailure, "wait for the services; they keep starting", ctx.Err())
		case err := <-exited:
			return nil, errs.Failure(errs.CodeFailure,
				"process-compose exited before the services were up:\n"+tail(Paths(c.root, c.bench).Output), err)
		case <-deadline.C:
			return nil, errs.Failure(errs.CodeFailure, fmt.Sprintf(
				"the services were not up after %s: %s", timeout, describe(last)), nil)
		case <-tick.C:
		}
	}
}

// ready reports whether every process of interest has settled. A process
// process-compose lists as running before it reports its pid has not: its
// group could not be recorded, and stop would have no handle on it.
func ready(ps []Proc, names []string) bool {
	if len(ps) == 0 {
		return false
	}
	for _, p := range ps {
		if len(names) > 0 && !slices.Contains(names, p.Name) {
			continue
		}
		switch p.Status {
		case StateRunning:
			if p.Pid <= 0 {
				return false
			}
		case StateCompleted, StateDisabled:
		default:
			return false
		}
	}
	return true
}

func describe(ps []Proc) string {
	if len(ps) == 0 {
		return "process-compose listed no processes"
	}
	parts := make([]string, len(ps))
	for i, p := range ps {
		parts[i] = p.Name + " " + p.Status
	}
	return strings.Join(parts, ", ")
}

// tail returns the last lines of the file at path, or a note that it
// could not be read.
func tail(path string) string {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return "(no output: " + err.Error() + ")"
	}
	lines := strings.Split(string(bytes.TrimRight(data, "\n")), "\n")
	if len(lines) > outputTail {
		lines = lines[len(lines)-outputTail:]
	}
	return strings.Join(lines, "\n")
}

// launcherRecord is the record of a new launcher with no children yet. A
// start time or boot id that cannot be read is recorded empty, and a group
// recorded that way is never signalled.
func launcherRecord(sock string, pid int) procs.Record {
	boot, bootErr := bootID()
	start, startErr := startTime(pid)
	if bootErr != nil || startErr != nil {
		boot, start = "", 0
	}
	return procs.Record{
		Socket:    sock,
		BootID:    boot,
		Launcher:  procs.Group{Pid: pid, Start: start},
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
}

// recordChildren rewrites the children of the record under root from a
// process list. A process that is not running is recorded as pending, with
// pid 0.
func recordChildren(root string, ps []Proc) error {
	children := make([]procs.Child, 0, len(ps))
	for _, p := range ps {
		child := procs.Child{Name: p.Name}
		if p.Status == StateRunning && p.Pid > 0 {
			child.Pid = p.Pid
			// Unreadable means gone, or a platform without start times;
			// either way 0 keeps the group from ever being signalled.
			if start, err := startTime(p.Pid); err == nil {
				child.Start = start
			}
		}
		children = append(children, child)
	}
	return procs.Update(root, func(rec *procs.Record) error {
		rec.Children = children
		return nil
	})
}

// Refresh lists the processes of the bench's running daemon and rewrites
// the children of its record.
func Refresh(ctx context.Context, r run.Runner, b Bench) error {
	c, err := running(ctx, r, b)
	if err != nil {
		return err
	}
	ps, err := c.list(ctx)
	if err != nil {
		return err
	}
	return recordChildren(c.root, ps)
}

// StatusOf reports the bench's services. When the daemon answers, the
// processes come from it and the record is refreshed; otherwise they come
// from the record: the daemon is not running, and each child whose group
// the pid-reuse guard confirms is Orphaned.
func StatusOf(ctx context.Context, r run.Runner, b Bench) (Status, error) {
	root, dir, err := b.abs()
	if err != nil {
		return Status{}, err
	}
	rec, found, err := procs.Load(root)
	if err != nil || !found || rec.Socket == "" {
		return Status{}, err
	}
	if st, live, err := liveStatus(ctx, r, root, dir, rec.Socket); live || err != nil {
		return st, err
	}
	// The daemon is gone, so nothing is running; a child that still runs
	// under the guard's verdict is orphaned.
	st := Status{Socket: rec.Socket}
	for _, ch := range rec.Children {
		p := Proc{Name: ch.Name, Status: StateStopped, Pid: ch.Pid}
		if ch.Pid > 0 && verify(procs.Group{Pid: ch.Pid, Start: ch.Start}, rec.BootID).kind == verdictOK {
			p.Status = StateOrphaned
		}
		st.Processes = append(st.Processes, p)
	}
	return st, nil
}

// liveStatus lists the processes of the daemon on sock and refreshes the
// record; live is false when no daemon answers. A daemon killed a moment
// ago can still accept a connection before it exits, so a failed list
// means no daemon once the socket stops answering.
func liveStatus(ctx context.Context, r run.Runner, root, dir, sock string) (Status, bool, error) {
	if !answers(ctx, sock) {
		return Status{}, false, nil
	}
	ps, err := newClient(r, root, dir, sock).list(ctx)
	if err != nil {
		if answers(ctx, sock) {
			return Status{}, true, err
		}
		return Status{}, false, nil
	}
	if err = recordChildren(root, ps); err != nil {
		return Status{}, true, err
	}
	return Status{Running: true, Socket: sock, Processes: ps}, true, nil
}

// Answers reports whether the bench's recorded process-compose answers on
// its socket. A bench with no record has none.
func Answers(ctx context.Context, b Bench) (bool, error) {
	root, _, err := b.abs()
	if err != nil {
		return false, err
	}
	rec, found, err := procs.Load(root)
	if err != nil {
		return false, err
	}
	return found && rec.Socket != "" && answers(ctx, rec.Socket), nil
}

// StopProcesses stops the named processes over the socket; the daemon and
// the other processes keep running.
func StopProcesses(ctx context.Context, r run.Runner, b Bench, names []string) error {
	c, err := running(ctx, r, b)
	if err != nil {
		return err
	}
	if err := c.stopProcs(ctx, names); err != nil {
		return err
	}
	return Refresh(ctx, r, b)
}

// StartProcesses starts the named processes over the socket, waits until
// they run and refreshes the record.
func StartProcesses(ctx context.Context, r run.Runner, b Bench, names []string) error {
	c, err := running(ctx, r, b)
	if err != nil {
		return err
	}
	if err = c.startProcs(ctx, names); err != nil {
		return err
	}
	ps, err := c.waitReady(ctx, nil, defaultReadyTimeout, names)
	if err != nil {
		return err
	}
	return recordChildren(c.root, ps)
}

// running returns a client for the bench's daemon, as recorded, when it
// answers.
func running(ctx context.Context, r run.Runner, b Bench) (*client, error) {
	root, dir, err := b.abs()
	if err != nil {
		return nil, err
	}
	rec, found, err := procs.Load(root)
	if err != nil {
		return nil, err
	}
	if !found || rec.Socket == "" || !answers(ctx, rec.Socket) {
		return nil, errs.Failure(errs.CodeFailure, "the services are not running; run weg start", nil)
	}
	return newClient(r, root, dir, rec.Socket), nil
}

func progressf(w io.Writer, format string, args ...any) {
	if w != nil {
		_, _ = fmt.Fprintf(w, format, args...)
	}
}
