package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/run"
)

// Process states process-compose reports.
const (
	StateRunning   = "Running"
	StateCompleted = "Completed"
	StateDisabled  = "Disabled"
	// StateStopped is weg's own: a recorded process whose group is gone.
	StateStopped = "Stopped"
	// StateOrphaned is weg's own: a recorded process that still runs after
	// its daemon is gone.
	StateOrphaned = "Orphaned"
)

// dialTimeout bounds the socket probe.
const dialTimeout = time.Second

// Proc is one process as process-compose lists it.
type Proc struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Pid    int    `json:"pid"`
}

// client drives the process-compose serving one bench. The record and the
// run files live under root; the commands run in bench.
type client struct {
	r     run.Runner
	root  string
	bench string
	sock  string
	pcLog string
}

func newClient(r run.Runner, root, bench, sock string) *client {
	return &client{r: r, root: root, bench: bench, sock: sock, pcLog: Paths(root, bench).PCLog}
}

// pcArgv is the one place a process-compose argv is built: head, then
// -U -u <sock>, then rest. Every call reaches the daemon over its unix
// socket, never over TCP.
func pcArgv(sock string, head []string, rest ...string) []string {
	argv := make([]string, 0, len(head)+len(rest)+4)
	argv = append(argv, "process-compose")
	argv = append(argv, head...)
	argv = append(argv, "-U", "-u", sock)
	return append(argv, rest...)
}

// cmd runs argv inside the bench's devbox shell when the bench has a
// devbox.json, so the pinned process-compose and the bench's tools are on
// PATH; otherwise it runs argv as it is.
func (c *client) cmd(argv []string) run.Cmd {
	cmd := run.Cmd{
		Name: argv[0],
		Args: argv[1:],
		Dir:  c.bench,
		Env:  append(os.Environ(), "PC_LOG_FILE="+c.pcLog),
	}
	if _, err := os.Stat(filepath.Join(c.bench, "devbox.json")); err == nil {
		cmd.Name = "devbox"
		cmd.Args = append([]string{"run", "-q", "-c", c.bench, "--"}, argv...)
	}
	return cmd
}

func (c *client) output(ctx context.Context, sub ...string) ([]byte, error) {
	return c.r.Output(ctx, c.cmd(pcArgv(c.sock, sub)))
}

// list returns every configured process, sorted by name.
func (c *client) list(ctx context.Context) ([]Proc, error) {
	out, err := c.output(ctx, "process", "list", "-o", "json")
	if err != nil {
		return nil, err
	}
	var procs []Proc
	if err := json.Unmarshal(out, &procs); err != nil {
		return nil, errs.Failure(errs.CodeFailure, "parse the process list of process-compose", err)
	}
	slices.SortFunc(procs, func(a, b Proc) int { return strings.Compare(a.Name, b.Name) })
	return procs, nil
}

// stopProcs stops the named processes and leaves the daemon running while
// any other process still runs.
func (c *client) stopProcs(ctx context.Context, names []string) error {
	if len(names) == 0 {
		return nil
	}
	_, err := c.output(ctx, append([]string{"process", "stop"}, names...)...)
	return err
}

// startProcs starts the named processes; process-compose takes one per call.
func (c *client) startProcs(ctx context.Context, names []string) error {
	for _, name := range names {
		if _, err := c.output(ctx, "process", "start", name); err != nil {
			return err
		}
	}
	return nil
}

// down asks the daemon to stop every process and exit, giving up after
// timeout. It returns once the request is accepted, before the processes
// have exited.
func (c *client) down(ctx context.Context, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_, err := c.output(ctx, "down")
	return err
}

// version returns the process-compose version without its leading v.
func (c *client) version(ctx context.Context) (string, error) {
	out, err := c.output(ctx, "version")
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(out)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "Version:"); ok {
			return strings.TrimPrefix(strings.TrimSpace(v), "v"), nil
		}
	}
	return "", errs.Failure(errs.CodeFailure, "process-compose version printed no version", nil)
}

// checkVersion refuses a process-compose older than the pinned one.
func (c *client) checkVersion(ctx context.Context) error {
	have, err := c.version(ctx)
	if err != nil {
		return err
	}
	want := compat.ProcessComposePin()
	if versionLess(have, want) {
		return errs.Failure(errs.CodeFailure, fmt.Sprintf(
			"process-compose %s is older than %s; pin process-compose@%s in devbox.json and run devbox install",
			have, want, want), nil)
	}
	return nil
}

// versionLess compares dotted versions numerically. A part that does not
// start with digits counts as 0.
func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(pa), len(pb)) {
		x, y := versionPart(pa, i), versionPart(pb, i)
		if x != y {
			return x < y
		}
	}
	return false
}

func versionPart(parts []string, i int) int {
	if i >= len(parts) {
		return 0
	}
	digits := parts[i]
	if end := strings.IndexFunc(digits, func(r rune) bool { return r < '0' || r > '9' }); end >= 0 {
		digits = digits[:end]
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0
	}
	return n
}

// answers reports whether something accepts connections on sock. A stale
// socket file left by a killed daemon refuses them.
func answers(ctx context.Context, sock string) bool {
	d := net.Dialer{Timeout: dialTimeout}
	conn, err := d.DialContext(ctx, "unix", sock)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
