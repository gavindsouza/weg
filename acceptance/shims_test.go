package acceptance

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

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
// `devbox run -c <dir> -- <prog> args...` call the shim runs for real. It
// does so only when the script set no FAKE_DEVBOX_STDOUT, so the scripts
// that fake devbox's output keep doing so.
func devboxPassThrough(name, env string, args []string) (dir string, argv []string, ok bool) {
	if name != "devbox" || os.Getenv(env+"_STDOUT") != "" {
		return "", nil, false
	}
	if len(args) < 5 || args[0] != "run" || args[1] != "-c" || args[3] != "--" {
		return "", nil, false
	}
	return args[2], args[4:], true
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
