package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/procs"
	"github.com/gavindsouza/weg/internal/run"
)

const (
	defaultDownTimeout = 5 * time.Second
	defaultWaitTimeout = 30 * time.Second
	defaultTermGrace   = 10 * time.Second
	// stopPoll spaces the checks while waiting for groups to exit.
	stopPoll = 100 * time.Millisecond
)

// StopOptions tunes Stop.
type StopOptions struct {
	// Progress receives one line per step; nil discards them.
	Progress io.Writer
	// DownTimeout bounds process-compose down; zero means 5 s.
	DownTimeout time.Duration
	// WaitTimeout bounds the wait for everything to exit after down; zero
	// means 30 s.
	WaitTimeout time.Duration
	// TermGrace is how long a group has after SIGTERM, and again after
	// SIGKILL; zero means 10 s.
	TermGrace time.Duration
}

// Outcome is what Stop found.
type Outcome string

const (
	// NotRunning: nothing of the bench was running; nothing was signalled.
	NotRunning Outcome = "not_running"
	// Stopped: every recorded group has exited.
	Stopped Outcome = "stopped"
)

// StopResult reports a Stop.
type StopResult struct {
	Outcome Outcome `json:"outcome"`
	// Forced is set when down did not stop the bench and the recorded
	// groups were signalled.
	Forced bool `json:"forced,omitempty"`
	// Pending names recorded processes that had no pid. They were not
	// signalled.
	Pending []string `json:"pending,omitempty"`
}

// stopper carries one Stop.
type stopper struct {
	r    run.Runner
	dir  string
	sock string
	opts StopOptions
}

// Stop stops the bench's services and returns once every recorded process
// group has exited. When process-compose answers on the socket, the record
// of its children is refreshed and it is asked to go down. When that fails
// or the bench does not exit in time, the launcher group and then each
// recorded child group still alive get SIGTERM and later SIGKILL, each
// only after the pid-reuse guard passes. A group the guard cannot verify
// is never signalled; Stop then fails and names it with its members. The
// record is removed only once every recorded group is gone. A stale socket
// file is left for process-compose, which replaces it at the next up.
func Stop(ctx context.Context, r run.Runner, b Bench, opts StopOptions) (StopResult, error) {
	s, rec, err := newStopper(r, b, opts)
	if err != nil {
		return StopResult{}, err
	}
	if !answers(ctx, s.sock) {
		if !anyAlive(rec) {
			return StopResult{Outcome: NotRunning}, procs.Remove(s.dir)
		}
		progressf(s.opts.Progress, "process-compose does not answer on %s\n", s.sock)
		return s.force(ctx, rec)
	}
	rec, err = s.down(ctx, rec)
	if err == nil {
		var gone bool
		if gone, err = s.waitGone(ctx, rec); err != nil {
			return StopResult{}, err
		}
		if gone {
			return StopResult{Outcome: Stopped, Pending: pending(rec)}, procs.Remove(s.dir)
		}
		err = fmt.Errorf("the services were still running after %s", s.opts.WaitTimeout)
	}
	if ctx.Err() != nil {
		return StopResult{}, fmt.Errorf("stop the services: %w", ctx.Err())
	}
	if len(recordedGroups(rec)) == 0 {
		return StopResult{}, errs.Failure(errs.CodeFailure,
			"process-compose on "+s.sock+" did not stop and no process group of it is recorded", err)
	}
	progressf(s.opts.Progress, "process-compose did not stop the bench (%v)\n", err)
	return s.force(ctx, rec)
}

// newStopper loads the bench's record, an empty one when there is none,
// and finds its socket: the recorded one, else where Start would put it.
func newStopper(r run.Runner, b Bench, opts StopOptions) (*stopper, *procs.Record, error) {
	dir, err := filepath.Abs(b.Dir)
	if err != nil {
		return nil, nil, errs.Failure(errs.CodeFailure, "resolve the bench directory", err)
	}
	rec, found, err := procs.Load(dir)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		rec = &procs.Record{}
	}
	s := &stopper{r: r, dir: dir, sock: rec.Socket, opts: opts.withDefaults()}
	if s.sock == "" {
		if s.sock, err = SocketPath(dir, os.Getenv); err != nil {
			return nil, nil, err
		}
	}
	return s, rec, nil
}

func (o StopOptions) withDefaults() StopOptions {
	if o.DownTimeout == 0 {
		o.DownTimeout = defaultDownTimeout
	}
	if o.WaitTimeout == 0 {
		o.WaitTimeout = defaultWaitTimeout
	}
	if o.TermGrace == 0 {
		o.TermGrace = defaultTermGrace
	}
	return o
}

// down refreshes the record of the children and asks the daemon to go
// down. It returns the record as refreshed.
func (s *stopper) down(ctx context.Context, rec *procs.Record) (*procs.Record, error) {
	c := newClient(s.r, s.dir, s.sock)
	rec, err := s.refresh(ctx, c, rec)
	if err != nil {
		return rec, err
	}
	progressf(s.opts.Progress, "Stopping process-compose on %s\n", s.sock)
	return rec, c.down(ctx, s.opts.DownTimeout)
}

// refresh records the children the daemon lists and returns the record
// as saved. When the list fails, rec is kept as it is.
func (s *stopper) refresh(ctx context.Context, c *client, rec *procs.Record) (*procs.Record, error) {
	ps, err := c.list(ctx)
	if err != nil {
		progressf(s.opts.Progress, "Could not list the processes (%v); stopping with the record as it is\n", err)
		return rec, nil
	}
	if err = recordChildren(s.dir, ps); err != nil {
		return rec, err
	}
	fresh, found, err := procs.Load(s.dir)
	if err != nil || !found {
		return rec, err
	}
	return fresh, nil
}

// waitGone waits until the socket file is gone and no recorded group has
// members. It reports false when WaitTimeout passes first.
func (s *stopper) waitGone(ctx context.Context, rec *procs.Record) (bool, error) {
	groups := recordedGroups(rec)
	return poll(ctx, s.opts.WaitTimeout, func() bool {
		if _, err := os.Lstat(s.sock); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
		for _, g := range groups {
			if groupAlive(g.Pid) {
				return false
			}
		}
		return true
	})
}

// force signals the launcher group and then each recorded child group still
// alive, each through the guard.
func (s *stopper) force(ctx context.Context, rec *procs.Record) (StopResult, error) {
	res := StopResult{Outcome: Stopped, Forced: true, Pending: pending(rec)}
	for _, name := range res.Pending {
		progressf(s.opts.Progress, "%s has no recorded process group; it is not signalled\n", name)
	}
	var unverified []string
	for _, g := range recordedGroups(rec) {
		problem, err := s.terminate(ctx, g, rec.BootID)
		if err != nil {
			return StopResult{}, err
		}
		if problem != "" {
			unverified = append(unverified, problem)
		}
	}
	if len(unverified) > 0 {
		return StopResult{}, errs.Failure(errs.CodeFailure,
			"these process groups of the bench were not signalled, because they could not be verified "+
				"as the ones weg started; check them and stop them yourself:\n  "+
				strings.Join(unverified, "\n  "), nil)
	}
	return res, procs.Remove(s.dir)
}

// terminate sends SIGTERM to group g and, if it is still alive after the
// grace period, SIGKILL; each signal goes only through the guard. It
// returns a description of the group when the guard refused it or it
// survived SIGKILL.
func (s *stopper) terminate(ctx context.Context, g namedGroup, boot string) (string, error) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		if !groupAlive(g.Pid) {
			return "", nil
		}
		v, err := signalGroup(g.Group, boot, sig)
		if err != nil {
			return "", errs.Failure(errs.CodeFailure, "signal "+g.name, err)
		}
		switch v.kind {
		case verdictGone:
			return "", nil
		case verdictAmbiguous, verdictUnsupported:
			return describeGroup(g, v), nil
		case verdictOK:
		}
		progressf(s.opts.Progress, "Sent %s to %s (process group %d)\n", sig, g.name, g.Pid)
		gone, err := poll(ctx, s.opts.TermGrace, func() bool { return !groupAlive(g.Pid) })
		if err != nil || gone {
			return "", err
		}
	}
	return fmt.Sprintf("%s (process group %d) survived SIGKILL", g.name, g.Pid), nil
}

// namedGroup is a recorded group with the name it is reported under.
type namedGroup struct {
	procs.Group

	name string
}

// recordedGroups returns the launcher group and each child group with a
// pid, in that order.
func recordedGroups(rec *procs.Record) []namedGroup {
	var groups []namedGroup
	if rec.Launcher.Pid != 0 {
		groups = append(groups, namedGroup{Group: rec.Launcher, name: "process-compose"})
	}
	for _, c := range rec.Children {
		if c.Pid != 0 {
			groups = append(groups, namedGroup{Group: procs.Group{Pid: c.Pid, Start: c.Start}, name: c.Name})
		}
	}
	return groups
}

// pending returns the names of recorded children without a pid.
func pending(rec *procs.Record) []string {
	var names []string
	for _, c := range rec.Children {
		if c.Pid == 0 {
			names = append(names, c.Name)
		}
	}
	return names
}

// anyAlive reports whether a recorded group has members.
func anyAlive(rec *procs.Record) bool {
	for _, g := range recordedGroups(rec) {
		if groupAlive(g.Pid) {
			return true
		}
	}
	return false
}

// describeGroup names a group the guard refused, its members and why.
func describeGroup(g namedGroup, v verdict) string {
	pids := make([]string, len(v.members))
	for i, m := range v.members {
		pids[i] = strconv.Itoa(m.Pid)
	}
	members := "members unknown"
	if len(pids) > 0 {
		members = "members " + strings.Join(pids, ", ")
	}
	return fmt.Sprintf("%s (process group %d, %s): %s", g.name, g.Pid, members, v.reason)
}

// poll calls done every stopPoll until it returns true, which poll then
// reports, or until timeout passes, which it reports as false.
func poll(ctx context.Context, timeout time.Duration, done func() bool) (bool, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(stopPoll)
	defer tick.Stop()
	for {
		if done() {
			return true, nil
		}
		select {
		case <-ctx.Done():
			return false, fmt.Errorf("stop the services: %w", ctx.Err())
		case <-deadline.C:
			return done(), nil
		case <-tick.C:
		}
	}
}
