package acceptance

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

// The shims run inside the test binary: testscript installs a copy of it
// under each name on PATH, and Main dispatches on the name it was run as.
// None of them reaches a real tool, a network or the machine's services,
// except git, which passes local work through to the real git.

// shim returns the entry point of a fake tool. It records its argv, prints
// the file named by FAKE_<NAME>_STDOUT and exits with FAKE_<NAME>_EXIT.
func shim(name string) func() {
	return func() {
		os.Exit(fakeTool(name, iostreams.System(), os.Args[1:]))
	}
}

func fakeTool(name string, s *iostreams.IOStreams, args []string) int {
	if err := recordCall(name, args); err != nil {
		_, _ = fmt.Fprintf(s.ErrOut, "%s (fake): %v\n", name, err)
		return 1
	}
	env := "FAKE_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
	if dir, argv, ok := devboxPassThrough(name, env, args); ok {
		return passThrough(s, dir, argv)
	}
	if name == "uv" && len(args) > 0 && args[0] == "venv" && os.Getenv("FAKE_UV_PYTHON") != "" {
		if err := fakeVenv(args[1:]); err != nil {
			_, _ = fmt.Fprintf(s.ErrOut, "uv (fake): %v\n", err)
			return 1
		}
		return 0
	}
	if file := os.Getenv(env + "_STDOUT"); file != "" {
		data, err := readWorkFile(file)
		if err != nil {
			_, _ = fmt.Fprintf(s.ErrOut, "%s (fake): %v\n", name, err)
			return 1
		}
		_, _ = s.Out.Write(data)
	}
	code := os.Getenv(env + "_EXIT")
	if code == "" {
		return 0
	}
	n, err := strconv.Atoi(code)
	if err != nil {
		_, _ = fmt.Fprintf(s.ErrOut, "%s (fake): %s_EXIT=%q is not a number\n", name, env, code)
		return 1
	}
	return n
}

// devboxPassThrough reports the directory and command of a
// `devbox run [-q] -c <dir> -- <prog> args...` call the shim runs for real.
// It does so only when the script set no FAKE_DEVBOX_STDOUT, so the scripts
// that fake devbox's output keep doing so.
func devboxPassThrough(name, env string, args []string) (dir string, argv []string, ok bool) {
	if name != "devbox" || os.Getenv(env+"_STDOUT") != "" {
		return "", nil, false
	}
	if len(args) < 1 || args[0] != "run" {
		return "", nil, false
	}
	args = args[1:]
	if len(args) > 0 && args[0] == "-q" {
		args = args[1:]
	}
	if len(args) < 4 || args[0] != "-c" || args[2] != "--" {
		return "", nil, false
	}
	return args[1], args[3:], true
}

// passThrough runs argv in dir as a child of the shim, as devbox does in
// its project: with the shim's own streams and environment, and with
// descriptor 3 handed on when the caller opened one and
// FAKE_DEVBOX_CLOSE_FD3 is not 1, which stands in for a wrapper that closes
// it. The shim cannot exec in place, which forbidigo bans.
func passThrough(s *iostreams.IOStreams, dir string, argv []string) int {
	cmd := run.Cmd{
		Name: argv[0], Args: argv[1:], Dir: dir, Env: os.Environ(),
		Stdin: s.In, Stdout: s.Out, Stderr: s.ErrOut,
	}
	var st syscall.Stat_t
	if syscall.Fstat(3, &st) == nil {
		if os.Getenv("FAKE_DEVBOX_CLOSE_FD3") == "1" {
			// The shim inherited the descriptor without close-on-exec, so
			// it would reach the child unless it is marked.
			syscall.CloseOnExec(3)
		} else {
			cmd.ExtraFiles = []*os.File{os.NewFile(3, "fd3")}
		}
	}
	err := run.Exec{}.Run(context.Background(), cmd)
	var exit *run.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit) && exit.Code > 0:
		return exit.Code
	default:
		_, _ = fmt.Fprintf(s.ErrOut, "devbox (fake): %v\n", err)
		return 1
	}
}

// fakeVenv stands in for `uv venv <dir> --python <py> ...` when
// FAKE_UV_PYTHON names a script in $WORK: it makes <dir>, which must be in
// $WORK, a virtual environment of Python <py> whose bin/python is a copy
// of that script, as uv would make one with a real interpreter. Like uv, it
// refuses a directory that holds one already unless --clear is given.
func fakeVenv(args []string) error {
	i := slices.Index(args, "--python")
	if len(args) == 0 || i < 0 || i+1 >= len(args) {
		return fmt.Errorf("unsupported venv call %q", args)
	}
	python, err := readWorkFile(os.Getenv("FAKE_UV_PYTHON"))
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(os.Getenv("WORK"))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	dir, err := filepath.Rel(os.Getenv("WORK"), args[0])
	if err != nil {
		return err
	}
	if _, err = root.Stat(filepath.Join(dir, "pyvenv.cfg")); err == nil && !slices.Contains(args, "--clear") {
		return fmt.Errorf("a virtual environment already exists at %s", args[0])
	}
	if err = root.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		return err
	}
	cfg := "home = /usr/bin\nversion_info = " + args[i+1] + ".0\n"
	if err = root.WriteFile(filepath.Join(dir, "pyvenv.cfg"), []byte(cfg), 0o644); err != nil {
		return err
	}
	return root.WriteFile(filepath.Join(dir, "bin", "python"), python, 0o755)
}

// readWorkFile reads a file inside the script's $WORK, so a fake tool can
// read its fixtures and nothing else on the machine.
func readWorkFile(name string) ([]byte, error) {
	work := os.Getenv("WORK")
	if work == "" {
		return nil, errors.New("WORK is not set")
	}
	if filepath.IsAbs(name) {
		rel, err := filepath.Rel(work, name)
		if err != nil {
			return nil, err
		}
		name = rel
	}
	root, err := os.OpenRoot(work)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile(name)
}

// recordCall appends argv as one line to $CALLS/<name>.log.
func recordCall(name string, args []string) error {
	dir := os.Getenv("CALLS")
	if dir == "" {
		return errors.New("CALLS is not set")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(name+".log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, strings.Join(append([]string{name}, args...), " "))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func shimGh() {
	s := iostreams.System()
	if err := recordCall("gh", os.Args[1:]); err != nil {
		_, _ = fmt.Fprintf(s.ErrOut, "gh (fake): %v\n", err)
	}
	_, _ = fmt.Fprintln(s.ErrOut, "gh (fake): not logged in")
	os.Exit(1)
}

func shimGit() {
	os.Exit(fakeGit(iostreams.System(), os.Args[1:]))
}

// fakeGit passes every call to the real git, except the ones that would
// reach a network: a clone of a network URL becomes an empty local
// repository, and fetch and ls-remote of one succeed with no output.
func fakeGit(s *iostreams.IOStreams, args []string) int {
	if err := recordCall("git", args); err != nil {
		_, _ = fmt.Fprintf(s.ErrOut, "git (fake): %v\n", err)
		return 1
	}
	globals, sub, rest := splitGitArgs(args)
	switch sub {
	case "clone":
		if url, dir, ok := networkClone(rest); ok {
			return fakeClone(s, globals, url, dir)
		}
	case "fetch", "ls-remote":
		for _, arg := range rest {
			if isNetworkURL(arg) {
				return 0
			}
		}
	}
	return realGit(s, args...)
}

// splitGitArgs splits argv into the options before the subcommand, the
// subcommand and its arguments.
func splitGitArgs(args []string) (globals []string, sub string, rest []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-C" || arg == "-c" || arg == "--git-dir" || arg == "--work-tree" || arg == "--namespace":
			if i+1 < len(args) {
				globals = append(globals, arg, args[i+1])
				i++
			}
		case strings.HasPrefix(arg, "-"):
			globals = append(globals, arg)
		default:
			return globals, arg, args[i+1:]
		}
	}
	return globals, "", nil
}

func isNetworkURL(arg string) bool {
	for _, prefix := range []string{"http://", "https://", "ssh://", "git@"} {
		if strings.HasPrefix(arg, prefix) {
			return true
		}
	}
	return false
}

// networkClone reports the URL and target directory of a clone of a
// network URL.
func networkClone(rest []string) (url, dir string, ok bool) {
	var positional []string
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		switch {
		case arg == "-b" || arg == "--branch" || arg == "--depth" || arg == "-o" || arg == "--origin":
			i++
		case strings.HasPrefix(arg, "-"):
		default:
			positional = append(positional, arg)
		}
	}
	if len(positional) == 0 || !isNetworkURL(positional[0]) {
		return "", "", false
	}
	url = positional[0]
	if len(positional) > 1 {
		return url, positional[1], true
	}
	return url, strings.TrimSuffix(path.Base(strings.TrimSuffix(url, "/")), ".git"), true
}

func fakeClone(s *iostreams.IOStreams, globals []string, url, dir string) int {
	if code := realGit(s, slices.Concat(globals, []string{"init", "-q", dir})...); code != 0 {
		return code
	}
	commit := []string{"-C", dir, "commit", "-q", "--allow-empty", "-m", "fake clone of " + url}
	return realGit(s, slices.Concat(globals, commit)...)
}

func realGit(s *iostreams.IOStreams, args ...string) int {
	name := os.Getenv("WEG_TEST_REAL_GIT")
	if name == "" {
		_, _ = fmt.Fprintln(s.ErrOut, "git (fake): WEG_TEST_REAL_GIT is not set")
		return 1
	}
	err := run.Exec{}.Run(context.Background(), run.Cmd{
		Name: name, Args: args, Stdin: s.In, Stdout: s.Out, Stderr: s.ErrOut,
	})
	var exit *run.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit) && exit.Code > 0:
		return exit.Code
	default:
		_, _ = fmt.Fprintf(s.ErrOut, "git (fake): %v\n", err)
		return 1
	}
}

// The process-compose fake. `up ... -U -u <sock>` is a daemon that binds
// the unix socket and answers one request per connection, a line each:
//
//	list           the JSON process list: the file $FAKE_PROCESS_COMPOSE_PROCESSES
//	               names in $WORK, else one process web, Running, with the
//	               daemon's own pid
//	stop <names>   acknowledged
//	start <names>  acknowledged
//	down           acknowledged, then the daemon removes its socket and exits
//
// A daemon no script brought down exits once its $WORK is removed.
// The client forms (process list -o json, process stop|start, down) send
// their line to the -u socket and print the reply; a refused connection
// exits 1. version prints the pinned version. Every call is recorded in
// $CALLS/process-compose.log.

const (
	pcName = "process-compose"
	// pcDialTimeout bounds a client's connection to the daemon.
	pcDialTimeout = 2 * time.Second
	// pcWatch spaces the daemon's checks that its directory is still
	// there: a script's $WORK removed under it ends the daemon.
	pcWatch = 200 * time.Millisecond
	// pcLifetime ends a daemon no script brought down.
	pcLifetime = 5 * time.Minute
)

func shimProcessCompose() {
	os.Exit(fakeProcessCompose(iostreams.System(), os.Args[1:]))
}

func fakeProcessCompose(s *iostreams.IOStreams, args []string) int {
	if err := recordCall(pcName, args); err != nil {
		return pcFail(s, err)
	}
	sock, rest := pcSocket(args)
	if len(rest) == 0 {
		return pcFail(s, errors.New("no subcommand"))
	}
	if rest[0] == "version" {
		_, _ = fmt.Fprintf(s.Out, "Process Compose\nVersion:        v%s\n", compat.ProcessComposePin())
		return 0
	}
	if sock == "" {
		return pcFail(s, fmt.Errorf("%s without -U -u <socket>", rest[0]))
	}
	switch {
	case rest[0] == "up":
		return pcDaemon(s, sock)
	case rest[0] == "down":
		return pcRequest(s, sock, "down")
	case len(rest) >= 2 && rest[0] == "process" && rest[1] == "list":
		return pcRequest(s, sock, "list")
	case len(rest) >= 3 && rest[0] == "process" && (rest[1] == "stop" || rest[1] == "start"):
		return pcRequest(s, sock, strings.Join(rest[1:], " "))
	}
	return pcFail(s, fmt.Errorf("unsupported call %q", args))
}

func pcFail(s *iostreams.IOStreams, err error) int {
	_, _ = fmt.Fprintf(s.ErrOut, "%s (fake): %v\n", pcName, err)
	return 1
}

// pcSocket returns the socket of -U -u <sock> and the other arguments, in
// order. Without -U there is no socket.
func pcSocket(args []string) (sock string, rest []string) {
	unix := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-U":
			unix = true
		case "-u":
			if i+1 < len(args) {
				sock = args[i+1]
				i++
			}
		default:
			rest = append(rest, args[i])
		}
	}
	if !unix {
		return "", rest
	}
	return sock, rest
}

// pcRequest sends one line to the daemon on sock and prints its reply.
func pcRequest(s *iostreams.IOStreams, sock, line string) int {
	d := net.Dialer{Timeout: pcDialTimeout}
	conn, err := d.DialContext(context.Background(), "unix", filepath.Clean(sock))
	if err != nil {
		return pcFail(s, err)
	}
	defer func() { _ = conn.Close() }()
	if _, err = fmt.Fprintln(conn, line); err != nil {
		return pcFail(s, err)
	}
	if _, err = io.Copy(s.Out, conn); err != nil {
		return pcFail(s, err)
	}
	return 0
}

// pcDaemon serves sock until down, until the socket file disappears or
// until pcLifetime passes.
func pcDaemon(s *iostreams.IOStreams, sock string) int {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", filepath.Clean(sock))
	if err != nil {
		return pcFail(s, err)
	}
	go pcWatchSocket(ln)
	for {
		conn, err := ln.Accept()
		if err != nil {
			return 0
		}
		down := pcServe(conn)
		_ = conn.Close()
		if down {
			_ = ln.Close()
			return 0
		}
	}
}

// pcWatchSocket closes ln, which ends the daemon, once its working
// directory, the bench in the script's $WORK, is gone or the daemon has
// lived pcLifetime.
func pcWatchSocket(ln net.Listener) {
	deadline := time.Now().Add(pcLifetime)
	for time.Now().Before(deadline) {
		time.Sleep(pcWatch)
		if _, err := os.Getwd(); err != nil {
			break
		}
	}
	_ = ln.Close()
}

// pcServe answers one request and reports whether it was down.
func pcServe(conn net.Conn) bool {
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return false
	}
	words := strings.Fields(line)
	if len(words) == 0 {
		return false
	}
	switch words[0] {
	case "list":
		_, _ = conn.Write(pcList())
	case "down":
		_, _ = fmt.Fprintln(conn, "Stopped the project")
		return true
	default:
		_, _ = fmt.Fprintf(conn, "%s: %s\n", words[0], strings.Join(words[1:], ", "))
	}
	return false
}

// pcList returns the process list the daemon reports.
func pcList() []byte {
	if file := os.Getenv("FAKE_PROCESS_COMPOSE_PROCESSES"); file != "" {
		data, err := readWorkFile(file)
		if err != nil {
			// Not JSON, so the caller fails visibly.
			return fmt.Appendf(nil, "process-compose (fake): %v\n", err)
		}
		return data
	}
	return fmt.Appendf(nil, `[{"name":"web","status":"Running","pid":%d}]`+"\n", os.Getpid())
}
