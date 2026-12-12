package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
	svc "github.com/gavindsouza/weg/internal/services"
)

const (
	// defaultLines is how many lines of each log logs prints first.
	defaultLines = 100
	// followPoll spaces the checks for new log lines under -f.
	followPoll = 200 * time.Millisecond
	// logSuffix ends the name of every service log.
	logSuffix = ".log"
	// readChunk is how much logs reads at a time looking for the last lines.
	readChunk = 64 << 10
)

// LogsOptions holds what logs runs with.
type LogsOptions struct {
	IO *iostreams.IOStreams

	// Service names one log; empty prints every log.
	Service string
	Follow  bool
	Lines   int
	// Poll spaces the checks under Follow; zero means 200 ms.
	Poll time.Duration
}

const logsLong = `Print the logs of the bench's services.

Each service writes .weg/run/logs/<service>.log. With a service name, logs
prints the last lines of that log; without one, it prints every log, each
under a "==> name <==" header. -n sets how many lines of each log come
first (default 100, 0 for none). -f then keeps printing what the services
write until Ctrl-C.

The log lines go to stdout and nothing else does.

Examples:
  weg logs web
  weg logs -f
  weg logs worker -n 20 -f`

// NewCmdLogs returns the logs command. runF replaces the run, for tests of
// the flags; nil prints the logs.
func NewCmdLogs(f *cmdutil.Factory, runF func(*LogsOptions) error) *cobra.Command {
	opts := &LogsOptions{IO: f.IOStreams}
	cmd := &cobra.Command{
		Use:   "logs [service]",
		Short: "Show the logs of development services",
		Long:  logsLong,
		Args:  cmdutil.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				opts.Service = args[0]
			}
			if runF != nil {
				return runF(opts)
			}
			return runLogs(cmd.Context(), opts)
		},
	}
	fl := cmd.Flags()
	fl.BoolVarP(&opts.Follow, "follow", "f", false, "Keep printing new lines until Ctrl-C")
	fl.IntVarP(&opts.Lines, "lines", "n", defaultLines, "Lines of each log to print first")
	return cmd
}

func runLogs(ctx context.Context, o *LogsOptions) error {
	ctx, stop := cmdutil.InterruptContext(ctx)
	defer stop()
	return cmdutil.Interrupted(ctx, printLogs(ctx, o))
}

func printLogs(ctx context.Context, o *LogsOptions) error {
	if o.Lines < 0 {
		return errs.Usage(errs.CodeUsage, fmt.Sprintf("-n %d: the line count cannot be negative", o.Lines))
	}
	p, err := env.Find(".")
	if err != nil {
		return err
	}
	dir := svc.Paths(p.Root, p.BenchDir).Logs
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return errs.Failure(errs.CodeFailure, "no service logs in "+dir+"; weg start writes them", nil)
	}
	if err != nil {
		return errs.Failure(errs.CodeFailure, "open the log directory", err)
	}
	defer func() { _ = root.Close() }()
	t := &tailer{
		root: root, out: o.IO.Out, offsets: map[string]int64{}, files: map[string]os.FileInfo{}, all: o.Service == "",
	}
	names, err := t.names(o.Service)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := t.head(name, o.Lines); err != nil {
			return err
		}
	}
	if !o.Follow {
		return nil
	}
	poll := o.Poll
	if poll == 0 {
		poll = followPoll
	}
	return t.follow(ctx, o.Service, poll)
}

// tailer prints log files from one directory and remembers how far it
// printed each.
type tailer struct {
	root    *os.Root
	out     io.Writer
	offsets map[string]int64
	// files holds what each log was when last read, to tell a log replaced
	// by a new file.
	files map[string]os.FileInfo
	// all is set when every log prints, each under a header.
	all bool
	// printed is set once anything was printed, and last names the log
	// printed last, so a header appears only on a switch.
	printed bool
	last    string
}

// names returns the log files to print, by name: service's own, which must
// exist, or every log there is.
func (t *tailer) names(service string) ([]string, error) {
	if service != "" {
		name := service + logSuffix
		if _, err := t.root.Stat(name); err != nil {
			return nil, errs.Failure(errs.CodeFailure, "no log for "+service, err)
		}
		return []string{name}, nil
	}
	entries, err := fs.ReadDir(t.root.FS(), ".")
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "list the logs", err)
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), logSuffix) {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

// head prints the last n lines of log name and remembers its size.
func (t *tailer) head(name string, n int) error {
	f, err := t.root.Open(name)
	if err != nil {
		return errs.Failure(errs.CodeFailure, "open "+name, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return errs.Failure(errs.CodeFailure, "read "+name, err)
	}
	tail, err := lastLines(f, info.Size(), n)
	if err != nil {
		return errs.Failure(errs.CodeFailure, "read "+name, err)
	}
	t.offsets[name], t.files[name] = info.Size(), info
	return t.write(name, tail, t.all)
}

// follow prints what is appended to the logs every poll until ctx ends,
// and then returns its error. Without a service it also picks up logs
// that appear. A log that shrank was truncated, and one that is a new file
// was replaced; either prints from its start.
func (t *tailer) follow(ctx context.Context, service string, poll time.Duration) error {
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("follow the logs: %w", ctx.Err())
		case <-tick.C:
		}
		names, err := t.names(service)
		if err != nil {
			return err
		}
		for _, name := range names {
			if err := t.grown(name); err != nil {
				return err
			}
		}
	}
}

// grown prints what log name gained since it was last read.
func (t *tailer) grown(name string) error {
	f, err := t.root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errs.Failure(errs.CodeFailure, "open "+name, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return errs.Failure(errs.CodeFailure, "read "+name, err)
	}
	off := t.offsets[name]
	if prev, ok := t.files[name]; info.Size() < off || ok && !os.SameFile(prev, info) {
		off = 0
	}
	if info.Size() == off {
		t.offsets[name], t.files[name] = off, info
		return nil
	}
	buf := make([]byte, info.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil && !errors.Is(err, io.EOF) {
		return errs.Failure(errs.CodeFailure, "read "+name, err)
	}
	t.offsets[name], t.files[name] = info.Size(), info
	return t.write(name, buf, t.all && t.last != name)
}

// write prints data from log name, under its header when header is set.
// Headers after the first are set off by a blank line, as tail does.
func (t *tailer) write(name string, data []byte, header bool) error {
	var b bytes.Buffer
	if header {
		if t.printed {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "==> %s <==\n", strings.TrimSuffix(name, logSuffix))
	}
	b.Write(data)
	if b.Len() == 0 {
		return nil
	}
	if _, err := t.out.Write(b.Bytes()); err != nil {
		return errs.Failure(errs.CodeFailure, "write the logs", err)
	}
	t.printed, t.last = true, name
	return nil
}

// lastLines returns the last n lines of the first size bytes of f, reading
// back from the end a chunk at a time. A final line without a newline
// counts as a line.
func lastLines(f io.ReaderAt, size int64, n int) ([]byte, error) {
	if n == 0 || size == 0 {
		return nil, nil
	}
	var buf []byte
	for pos := size; pos > 0; {
		step := min(int64(readChunk), pos)
		pos -= step
		chunk := make([]byte, step)
		if _, err := f.ReadAt(chunk, pos); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("read the log: %w", err)
		}
		buf = append(chunk, buf...)
		if start, ok := nthLineFromEnd(buf, n); ok {
			return buf[start:], nil
		}
	}
	return buf, nil
}

// nthLineFromEnd returns where the n-th line from the end of buf starts,
// when buf holds the newline before it.
func nthLineFromEnd(buf []byte, n int) (int, bool) {
	end := len(buf)
	if buf[end-1] == '\n' {
		end--
	}
	for i := end - 1; i >= 0; i-- {
		if buf[i] != '\n' {
			continue
		}
		n--
		if n == 0 {
			return i + 1, true
		}
	}
	return 0, false
}
