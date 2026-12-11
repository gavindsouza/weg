package run

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
)

// fakePIDBase lies above every pid_max Linux and darwin allow, so a fake
// pid can never name a real process.
const fakePIDBase = 1 << 30

// Fake is a Runner for tests. It answers each call from the first
// registered stub whose pattern matches and records every call. A call no
// stub matches fails, so a test that runs something unexpected fails too.
type Fake struct {
	mu    sync.Mutex
	calls []Cmd
	stubs []*stub
	pids  int
	// inputs holds what each Stream call received, by its index in calls.
	inputs map[int][]byte
}

type stub struct {
	pattern *regexp.Regexp
	stdout  string
	code    int
	hits    int
}

var _ Runner = (*Fake)(nil)

// Register answers calls whose command line, the name and arguments joined
// by spaces, matches the regular expression pattern. A matching call writes
// stdout and fails with an *ExitError when code is not zero. It panics on
// an invalid pattern.
func (f *Fake) Register(pattern, stdout string, code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stubs = append(f.stubs, &stub{pattern: regexp.MustCompile(pattern), stdout: stdout, code: code})
}

// Calls returns a copy of the calls made so far, in order.
func (f *Fake) Calls() []Cmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Cmd(nil), f.calls...)
}

// Run answers c from its stub, writing the stub's stdout to c.Stdout.
func (f *Fake) Run(_ context.Context, c Cmd) error {
	s, err := f.match(c)
	if err != nil {
		return err
	}
	if err := writeStdout(c.Stdout, s.stdout); err != nil {
		return err
	}
	return s.result(c.Name)
}

// Output answers c from its stub, returning the stub's stdout.
func (f *Fake) Output(_ context.Context, c Cmd) ([]byte, error) {
	s, err := f.match(c)
	if err != nil {
		return nil, err
	}
	return []byte(s.stdout), s.result(c.Name)
}

// Start answers c from its stub, writing the stub's stdout to c.Stdout. The
// returned Process's Wait returns the stub's result.
func (f *Fake) Start(_ context.Context, c Cmd) (Process, error) {
	s, err := f.match(c)
	if err != nil {
		return nil, err
	}
	if err := writeStdout(c.Stdout, s.stdout); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.pids++
	pid := fakePIDBase + f.pids
	f.mu.Unlock()
	return &fakeProcess{pid: pid, result: s.result(c.Name)}, nil
}

// Stream answers c from its stub. The returned Stream records every write;
// its Close writes the stub's stdout to c.Stdout and returns the stub's
// result.
func (f *Fake) Stream(_ context.Context, c Cmd) (Stream, error) {
	s, call, err := f.matchCall(c)
	if err != nil {
		return nil, err
	}
	return &fakeStream{f: f, call: call, stub: s, cmd: c}, nil
}

// StreamInput returns the bytes call i, an index into Calls, received
// through a Stream, or nil when that call wrote nothing or was not a Stream.
func (f *Fake) StreamInput(i int) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.inputs[i]...)
}

func (f *Fake) match(c Cmd) (*stub, error) {
	s, _, err := f.matchCall(c)
	return s, err
}

// matchCall records c and returns its stub and its index in calls.
func (f *Fake) matchCall(c Cmd) (*stub, int, error) {
	line := strings.Join(append([]string{c.Name}, c.Args...), " ")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	call := len(f.calls) - 1
	for _, s := range f.stubs {
		if s.pattern.MatchString(line) {
			s.hits++
			return s, call, nil
		}
	}
	return nil, call, fmt.Errorf("run.Fake: no stub registered for %q", line)
}

// unused returns the patterns of stubs no call has matched.
func (f *Fake) unused() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var patterns []string
	for _, s := range f.stubs {
		if s.hits == 0 {
			patterns = append(patterns, s.pattern.String())
		}
	}
	return patterns
}

func (s *stub) result(name string) error {
	if s.code == 0 {
		return nil
	}
	return &ExitError{Name: name, Code: s.code}
}

func writeStdout(w io.Writer, stdout string) error {
	if w == nil || stdout == "" {
		return nil
	}
	if _, err := io.WriteString(w, stdout); err != nil {
		return fmt.Errorf("run.Fake: write stdout: %w", err)
	}
	return nil
}

type fakeStream struct {
	f    *Fake
	call int
	stub *stub
	cmd  Cmd
}

func (s *fakeStream) Write(p []byte) (int, error) {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	if s.f.inputs == nil {
		s.f.inputs = map[int][]byte{}
	}
	s.f.inputs[s.call] = append(s.f.inputs[s.call], p...)
	return len(p), nil
}

func (s *fakeStream) Close() error {
	if err := writeStdout(s.cmd.Stdout, s.stub.stdout); err != nil {
		return err
	}
	return s.stub.result(s.cmd.Name)
}

type fakeProcess struct {
	pid    int
	result error
	waited atomic.Bool
}

func (p *fakeProcess) Pid() int { return p.pid }

func (p *fakeProcess) Wait() error {
	p.waited.Store(true)
	return p.result
}

// Signal succeeds until Wait has returned, then reports the group gone, as
// a real group with no other members would.
func (p *fakeProcess) Signal(syscall.Signal) error {
	if p.waited.Load() {
		return fmt.Errorf("signal process group %d: %w", p.pid, ErrGroupGone)
	}
	return nil
}
