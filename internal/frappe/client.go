package frappe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
)

// The environment the helper reads at startup.
const (
	frappeArgvEnv = "WEG_FRAPPE_ARGV"
	execArgvEnv   = "WEG_EXEC_ARGV"
	replyFDInoEnv = "WEG_REPLY_FD_INO"
	replyFileEnv  = "WEG_REPLY_FILE"
)

// stderrTailSize is how much of the helper's stderr a failure without a
// reply quotes.
const stderrTailSize = 8 << 10

// replyGrace bounds the wait for descriptor 3 to reach end of file after
// the helper has exited, so a grandchild that inherited the pipe cannot hold
// weg. It matches run's wait delay for output pipes.
var replyGrace = 5 * time.Second

// Client runs helper calls against one site of a local bench.
type Client struct {
	Bench Bench
	Site  string
	// User is the Frappe user the helper acts as; empty is Administrator.
	User   string
	Runner run.Runner
	// CacheDir is where the helper is installed; empty is the user's cache
	// directory.
	CacheDir string
	// Stdout and Stderr receive the helper's own output, which is the
	// user's code's and Frappe's. Nil discards it.
	Stdout io.Writer
	Stderr io.Writer
}

// Exception is an error raised inside the helper, usually by Frappe. Type
// is the Python exception class name. Calls return it as the cause of an
// *errs.Error whose code follows from Type.
type Exception struct {
	Type      string `json:"type"`
	Message   string `json:"message"`
	Traceback string `json:"traceback"`
}

// Error returns "Type: Message".
func (e *Exception) Error() string {
	return e.Type + ": " + e.Message
}

// Traceback returns the Python traceback err carries, or "" when err is not
// an *Exception.
func Traceback(err error) string {
	var e *Exception
	if errors.As(err, &e) {
		return e.Traceback
	}
	return ""
}

// ProbeResult is what the probe verb reports: the channel the reply came
// on, "fd3" or "file", and the interpreter's version.
type ProbeResult struct {
	Channel string `json:"channel"`
	Python  string `json:"python"`
}

// Probe runs the helper without touching a site and reports which reply
// channel it chose. A wrapper that closed descriptor 3 shows as "file".
func (c *Client) Probe(ctx context.Context) (ProbeResult, error) {
	data, err := c.do(ctx, "probe", nil)
	if err != nil {
		return ProbeResult{}, err
	}
	var res ProbeResult
	if err := json.Unmarshal(data, &res); err != nil {
		return ProbeResult{}, errs.Failure(errs.CodeFailure, "decode the probe reply", err)
	}
	return res, nil
}

// Eval runs code on the site, connected as c.User, and commits when it
// finishes without an exception. filename names the code in tracebacks.
// What the code prints goes to c.Stdout.
func (c *Client) Eval(ctx context.Context, code, filename string) error {
	_, err := c.do(ctx, "eval", evalArgs{Code: code, Filename: filename})
	return err
}

type evalArgs struct {
	Code     string `json:"code"`
	Filename string `json:"filename,omitempty"`
}

// request is what the helper reads on stdin.
type request struct {
	Verb     string `json:"verb"`
	Site     string `json:"site"`
	SitesDir string `json:"sites_dir"`
	User     string `json:"user,omitempty"`
	Args     any    `json:"args"`
}

// reply is the one line the helper writes.
type reply struct {
	OK      bool            `json:"ok"`
	Channel string          `json:"channel"`
	Data    json.RawMessage `json:"data"`
	Error   *Exception      `json:"error"`
}

// do runs verb with args and returns the reply's data.
func (c *Client) do(ctx context.Context, verb string, args any) (json.RawMessage, error) {
	rep, err := c.exchange(ctx, verb, args)
	if err != nil {
		return nil, err
	}
	return rep.Data, nil
}

// exchange runs the helper once for verb and returns its decoded reply. It
// never runs a call twice.
func (c *Client) exchange(ctx context.Context, verb string, args any) (rep reply, err error) {
	helper, err := InstallHelper(c.CacheDir)
	if err != nil {
		return reply{}, err
	}
	body, err := json.Marshal(request{
		Verb: verb, Site: c.Site, SitesDir: c.Bench.SitesDir(), User: c.User, Args: args,
	})
	if err != nil {
		return reply{}, errs.Failure(errs.CodeFailure, "encode the helper request", err)
	}
	replyFile, err := fsutil.CreateTemp("", "weg-reply-*.json")
	if err != nil {
		return reply{}, errs.Failure(errs.CodeFailure, "create the helper's reply file", err)
	}
	defer func() {
		if rmErr := fsutil.Remove(replyFile); rmErr != nil && err == nil {
			err = errs.Failure(errs.CodeFailure, "remove the helper's reply file", rmErr)
		}
	}()
	tail := &tailBuffer{limit: stderrTailSize}
	cmd := argvCmd(c.Bench.helperArgv(helper))
	cmd.Dir = c.Bench.SitesDir()
	cmd.Stdin = bytes.NewReader(body)
	cmd.Stdout = c.Stdout
	cmd.Stderr = teeTail(c.Stderr, tail)
	done, err := c.launch(ctx, cmd, replyFile)
	if err != nil {
		return reply{}, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return reply{}, fmt.Errorf("helper %s: %w", verb, ctxErr)
	}
	line := done.line
	if len(line) == 0 {
		if line, err = os.ReadFile(filepath.Clean(replyFile)); err != nil {
			return reply{}, errs.Failure(errs.CodeFailure, "read the helper's reply file", err)
		}
	}
	return decodeReply(line, done.waitErr, tail)
}

// finished is how a launched helper ended: the line that arrived on
// descriptor 3, if any, and the process's own exit error.
type finished struct {
	line    []byte
	waitErr error
}

// launch starts cmd with a pipe on descriptor 3 and the reply file named in
// its environment, and waits for it.
func (c *Client) launch(ctx context.Context, cmd run.Cmd, replyFile string) (finished, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return finished{}, errs.Failure(errs.CodeFailure, "create the helper's reply pipe", err)
	}
	defer func() { _ = r.Close() }()
	ino, err := pipeInode(w)
	if err != nil {
		_ = w.Close()
		return finished{}, err
	}
	// Frappe derives the bench from where its package sits unless told: a
	// frappe linked by path would name another bench.
	cmd.Env = helperEnv(replyFDInoEnv+"="+ino, replyFileEnv+"="+replyFile, "FRAPPE_BENCH_ROOT="+c.Bench.Dir)
	cmd.ExtraFiles = []*os.File{w}
	proc, err := c.Runner.Start(ctx, cmd)
	// The child holds its own copy; weg's must go so the pipe can reach
	// end of file.
	_ = w.Close()
	if err != nil {
		return finished{}, err
	}
	lines := make(chan []byte, 1)
	go func() { lines <- readLine(r) }()
	waitErr := proc.Wait()
	return finished{line: awaitLine(lines, r), waitErr: waitErr}, nil
}

// readLine reads r up to and including the first newline. A line cut off
// before its newline is no reply.
func readLine(r io.Reader) []byte {
	line, err := bufio.NewReader(r).ReadBytes('\n')
	if err != nil {
		return nil
	}
	return line
}

// awaitLine waits at most replyGrace for the reader, then closes r, which
// ends a read that a grandchild holding the pipe would keep open.
func awaitLine(lines <-chan []byte, r *os.File) []byte {
	timer := time.NewTimer(replyGrace)
	defer timer.Stop()
	select {
	case line := <-lines:
		return line
	case <-timer.C:
		_ = r.Close()
		return <-lines
	}
}

// decodeReply turns the helper's line into a reply. An empty line means the
// helper exited without replying on either channel.
func decodeReply(line []byte, waitErr error, tail *tailBuffer) (reply, error) {
	if len(bytes.TrimSpace(line)) == 0 {
		msg := "the helper exited without a reply"
		if stderr := strings.TrimSpace(tail.String()); stderr != "" {
			msg += "; its stderr ends with:\n" + stderr + "\n"
		}
		return reply{}, errs.Failure(errs.CodeHelperNoReply, msg, waitErr)
	}
	var rep reply
	if err := json.Unmarshal(line, &rep); err != nil {
		return reply{}, errs.Failure(errs.CodeFailure, "decode the helper's reply", err)
	}
	if rep.OK {
		return rep, nil
	}
	if rep.Error == nil {
		return rep, exceptionError(&Exception{Type: "WegHelperError", Message: "the helper failed without saying why"})
	}
	return rep, exceptionError(rep.Error)
}

// helperEnv returns weg's environment without the helper's launch
// variables, which would switch its mode, followed by extra.
func helperEnv(extra ...string) []string {
	env := make([]string, 0, len(os.Environ())+len(extra))
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case frappeArgvEnv, execArgvEnv, replyFDInoEnv, replyFileEnv:
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

// helperArgv is the argv that starts the helper at path with the bench's
// Python, behind the bench's wrapper.
func (b Bench) helperArgv(path string) []string {
	return append(append([]string{}, b.Wrapper...), b.Python(), path)
}

// argvCmd starts argv[0] with the rest of argv as its arguments.
func argvCmd(argv []string) run.Cmd {
	return run.Cmd{Name: argv[0], Args: argv[1:]}
}

// teeTail sends output to w, when there is one, and to tail.
func teeTail(w io.Writer, tail *tailBuffer) io.Writer {
	if w == nil {
		return tail
	}
	return io.MultiWriter(w, tail)
}

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	limit int
	buf   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.limit; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	return string(t.buf)
}
