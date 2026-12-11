package run

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
)

func TestFakeMatches(t *testing.T) {
	t.Parallel()
	f := &Fake{}
	f.Register(`^git status --porcelain$`, " M a.py\n", 0)
	f.Register(`^git push`, "", 1)
	ctx := t.Context()

	var out strings.Builder
	err := f.Run(ctx, Cmd{Name: "git", Args: []string{"status", "--porcelain"}, Stdout: &out})
	if err != nil || out.String() != " M a.py\n" {
		t.Errorf("Run = %q, %v", out.String(), err)
	}

	got, err := f.Output(ctx, Cmd{Name: "git", Args: []string{"status", "--porcelain"}})
	if err != nil || string(got) != " M a.py\n" {
		t.Errorf("Output = %q, %v", got, err)
	}

	var ee *ExitError
	if err := f.Run(ctx, Cmd{Name: "git", Args: []string{"push", "origin"}}); !errors.As(err, &ee) || ee.Code != 1 {
		t.Errorf("Run of a failing stub = %v, want *ExitError code 1", err)
	}
	if calls := f.Calls(); len(calls) != 3 || calls[2].Args[1] != "origin" {
		t.Errorf("Calls = %+v", calls)
	}
	f.Verify(t)
}

func TestFakeUnmatched(t *testing.T) {
	t.Parallel()
	f := &Fake{}
	c := Cmd{Name: "bench", Args: []string{"migrate"}}
	if err := f.Run(t.Context(), c); err == nil || !strings.Contains(err.Error(), `"bench migrate"`) {
		t.Errorf("Run = %v, want an error naming the command", err)
	}
	if _, err := f.Output(t.Context(), c); err == nil {
		t.Error("Output of an unmatched call succeeded")
	}
	if _, err := f.Start(t.Context(), c); err == nil {
		t.Error("Start of an unmatched call succeeded")
	}
	if len(f.Calls()) != 3 {
		t.Errorf("unmatched calls were not recorded: %d", len(f.Calls()))
	}
}

func TestFakeStart(t *testing.T) {
	t.Parallel()
	f := &Fake{}
	f.Register(`^process-compose up`, "ready\n", 2)
	var out strings.Builder
	p, err := f.Start(t.Context(), Cmd{Name: "process-compose", Args: []string{"up"}, Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	if p.Pid() <= fakePIDBase || out.String() != "ready\n" {
		t.Errorf("pid/stdout = %d/%q", p.Pid(), out.String())
	}
	if err := p.Signal(syscall.SIGTERM); err != nil {
		t.Errorf("Signal before Wait = %v", err)
	}
	var ee *ExitError
	if err := p.Wait(); !errors.As(err, &ee) || ee.Code != 2 {
		t.Errorf("Wait = %v, want *ExitError code 2", err)
	}
	if err := p.Signal(syscall.SIGTERM); !errors.Is(err, ErrGroupGone) {
		t.Errorf("Signal after Wait = %v, want ErrGroupGone", err)
	}
}

func TestFakeWriteFailure(t *testing.T) {
	t.Parallel()
	f := &Fake{}
	f.Register(`^uv`, "out", 0)
	c := Cmd{Name: "uv", Stdout: failWriter{}}
	if err := f.Run(t.Context(), c); err == nil {
		t.Error("Run ignored a failed write")
	}
	if _, err := f.Start(t.Context(), c); err == nil {
		t.Error("Start ignored a failed write")
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

// recorder captures Errorf calls so Verify's failure can be asserted.
type recorder struct {
	testing.TB

	errors []string
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func TestFakeVerify(t *testing.T) {
	t.Parallel()
	f := &Fake{}
	f.Register(`^devbox run`, "", 0)
	f.Register(`^git fetch`, "", 0)
	if err := f.Run(t.Context(), Cmd{Name: "devbox", Args: []string{"run", "true"}}); err != nil {
		t.Fatal(err)
	}
	r := &recorder{TB: t}
	f.Verify(r)
	if len(r.errors) != 1 || !strings.Contains(r.errors[0], "^git fetch") {
		t.Errorf("Verify reported %q, want only the git fetch stub", r.errors)
	}
}

func TestFakeStream(t *testing.T) {
	t.Parallel()
	f := &Fake{}
	f.Register(`^git rev-parse`, "abc\n", 0)
	f.Register(`^git fast-import`, "imported\n", 0)
	ctx := t.Context()
	if _, err := f.Output(ctx, Cmd{Name: "git", Args: []string{"rev-parse", "HEAD"}}); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	s, err := f.Stream(ctx, Cmd{Name: "git", Args: []string{"fast-import", "--quiet"}, Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range []string{"blob\n", "data 0\n"} {
		if _, err := s.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	if out.String() != "" {
		t.Errorf("stdout written before Close: %q", out.String())
	}
	if err := s.Close(); err != nil || out.String() != "imported\n" {
		t.Errorf("Close = %v, stdout %q", err, out.String())
	}
	if got := string(f.StreamInput(1)); got != "blob\ndata 0\n" {
		t.Errorf("StreamInput(1) = %q", got)
	}
	if got := f.StreamInput(0); got != nil {
		t.Errorf("StreamInput of an Output call = %q, want nil", got)
	}
	if calls := f.Calls(); len(calls) != 2 || calls[1].Args[0] != "fast-import" {
		t.Errorf("Calls = %+v", calls)
	}
	f.Verify(t)
}

func TestFakeStreamUnmatched(t *testing.T) {
	t.Parallel()
	f := &Fake{}
	s, err := f.Stream(t.Context(), Cmd{Name: "git", Args: []string{"fast-import"}})
	if err == nil || s != nil || !strings.Contains(err.Error(), `"git fast-import"`) {
		t.Errorf("Stream = %v, %v; want an error naming the command", s, err)
	}
	if len(f.Calls()) != 1 {
		t.Errorf("unmatched Stream was not recorded: %d", len(f.Calls()))
	}
}

func TestFakeStreamFailure(t *testing.T) {
	t.Parallel()
	f := &Fake{}
	f.Register(`^git fast-import`, "", 128)
	s, err := f.Stream(t.Context(), Cmd{Name: "git", Args: []string{"fast-import"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write([]byte("malformed\n")); err != nil {
		t.Fatal(err)
	}
	var ee *ExitError
	if err := s.Close(); !errors.As(err, &ee) || ee.Code != 128 || ee.Name != "git" {
		t.Errorf("Close = %v, want *ExitError git/128", err)
	}
	if got := string(f.StreamInput(0)); got != "malformed\n" {
		t.Errorf("StreamInput(0) = %q", got)
	}
}
