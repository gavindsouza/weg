package root

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

func newRoot(t *testing.T) (*cobra.Command, *bytes.Buffer) {
	t.Helper()
	ios, _, out, _ := iostreams.Test()
	f := &cmdutil.Factory{
		IOStreams: ios,
		Runner:    &run.Fake{},
		Profile:   compat.Lookup,
		Version:   "1.2.3",
		Getenv:    func(string) string { return "" },
	}
	return NewCmdRoot(f), out
}

func execute(t *testing.T, args ...string) (*bytes.Buffer, error) {
	t.Helper()
	cmd, out := newRoot(t)
	cmd.SetArgs(args)
	return out, cmd.Execute()
}

// requireUsage fails unless err is an *errs.Error that exits 2.
func requireUsage(t *testing.T, err error) {
	t.Helper()
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("error %v (%T) is not an *errs.Error", err, err)
	}
	if e.Exit != errs.ExitUsage {
		t.Errorf("exit = %d, want %d (%v)", e.Exit, errs.ExitUsage, err)
	}
}

var wantGroups = map[string][]string{
	groupStart:  {"new", "init", "doctor"},
	groupLocal:  {"sync", "start", "stop", "restart", "status", "logs", "add", "remove", "site", "test"},
	groupRemote: {"remote"},
	groupShell:  {"doc", "call", "db", "py", "exec", "bench"},
	groupSelf:   {"version", "self", "completion"},
}

func TestTopLevelCommandsAreTheProposalSurface(t *testing.T) {
	t.Parallel()
	cmd, _ := newRoot(t)
	var got []string
	for _, c := range cmd.Commands() {
		got = append(got, c.Name())
	}
	want := strings.Fields("new init doctor sync start stop restart status logs add remove site test " +
		"remote doc call db py exec bench version self completion")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("commands = %v\nwant       %v", got, want)
	}
}

func TestCommandsSitInTheirHelpGroups(t *testing.T) {
	t.Parallel()
	cmd, _ := newRoot(t)
	var ids []string
	for _, g := range cmd.Groups() {
		ids = append(ids, g.ID)
	}
	if want := []string{groupStart, groupLocal, groupRemote, groupShell, groupSelf}; !slices.Equal(ids, want) {
		t.Errorf("groups = %v, want %v", ids, want)
	}
	for id, names := range wantGroups {
		for _, name := range names {
			c, _, err := cmd.Find([]string{name})
			if err != nil || c.Name() != name {
				t.Errorf("%s: not found: %v", name, err)
				continue
			}
			if c.GroupID != id {
				t.Errorf("%s: group = %q, want %q", name, c.GroupID, id)
			}
		}
	}
}

func TestGlobalFlags(t *testing.T) {
	t.Parallel()
	cmd, _ := newRoot(t)
	pf := cmd.PersistentFlags()
	for name, short := range map[string]string{"chdir": "C", "quiet": "q", "verbose": "v"} {
		fl := pf.Lookup(name)
		if fl == nil {
			t.Errorf("--%s is missing", name)
			continue
		}
		if fl.Shorthand != short {
			t.Errorf("--%s shorthand = %q, want %q", name, fl.Shorthand, short)
		}
	}
	for _, name := range []string{"output", "log-level", "config", "debug-categories", "yes"} {
		if pf.Lookup(name) != nil {
			t.Errorf("--%s is a global flag; it was removed", name)
		}
	}
}

func TestQuietReachesTheCommandsChatter(t *testing.T) {
	t.Parallel()
	ios, _, _, _ := iostreams.Test()
	f := &cmdutil.Factory{IOStreams: ios, Runner: &run.Fake{}, Profile: compat.Lookup}
	cmd := NewCmdRoot(f)
	if f.Chatter().Quiet {
		t.Fatal("quiet before -q was parsed")
	}
	if err := cmd.PersistentFlags().Parse([]string{"-q"}); err != nil {
		t.Fatal(err)
	}
	if !f.Chatter().Quiet {
		t.Error("-q did not reach f.Chatter")
	}
}

func TestCommandLineMistakesExitTwo(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"bogus"},
		{"remote", "bogus"},
		{"db", "bogus"},
		{"status", "--bogus"},
		{"remote", "login"},
		{"remote", "status", "extra"},
		{"--output", "json", "version"},
		{"-o", "json", "version"},
		{"completion", "powershell"},
		{"completion"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			out, err := execute(t, args...)
			requireUsage(t, err)
			if out.Len() != 0 {
				t.Errorf("stdout = %q, want nothing", out)
			}
		})
	}
}

func TestUnknownSubcommandSuggests(t *testing.T) {
	t.Parallel()
	_, err := execute(t, "remote", "pul")
	requireUsage(t, err)
	if !strings.Contains(err.Error(), "Did you mean this?\n\tpull") {
		t.Errorf("error = %q, want a suggestion of pull", err)
	}
}

func TestGroupWithoutArgumentsPrintsHelp(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{}, {"remote"}, {"self"}} {
		out, err := execute(t, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(out.String(), "Usage:") {
			t.Errorf("%v: stdout = %q, want help", args, out)
		}
	}
}

func TestMutuallyExclusiveFlagsAreAUsageError(t *testing.T) {
	t.Parallel()
	_, err := execute(t, "init", "--app", "--bench")
	if err == nil {
		t.Fatal("init --app --bench succeeded")
	}
	requireUsage(t, UsageError(err))
}

func TestUsageError(t *testing.T) {
	t.Parallel()
	own := errs.Refused(errs.CodeNeedsConfirmation, "pass --yes")
	plain := errors.New("boom")
	tests := []struct {
		err  error
		want int
	}{
		{nil, errs.ExitOK},
		{own, errs.ExitRefused},
		{plain, errs.ExitFailure},
		{errors.New(`unknown command "x" for "weg"`), errs.ExitUsage},
		{errors.New("required flag(s) \"name\" not set"), errs.ExitUsage},
		{errors.New("at least one of the flags in the group [a b] is required"), errs.ExitUsage},
	}
	for _, tt := range tests {
		if got := errs.ExitCode(UsageError(tt.err)); got != tt.want {
			t.Errorf("UsageError(%v) exits %d, want %d", tt.err, got, tt.want)
		}
	}
	if !errors.Is(UsageError(own), own) || !errors.Is(UsageError(plain), plain) {
		t.Error("UsageError changed an error it does not map")
	}
}

func TestCompletionScripts(t *testing.T) {
	t.Parallel()
	for shell, marker := range map[string]string{
		"bash": "complete -o default -F __start_weg weg",
		"zsh":  "#compdef weg",
		"fish": "complete -c weg",
	} {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			out, err := execute(t, "completion", shell)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), marker) {
				t.Errorf("%s script lacks %q", shell, marker)
			}
		})
	}
}

func TestVersionFlag(t *testing.T) {
	t.Parallel()
	out, err := execute(t, "--version")
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != "weg version 1.2.3\n" {
		t.Errorf("--version = %q", out)
	}
}

func TestChdirChangesTheWorkingDirectory(t *testing.T) {
	start, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(start)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	_, err = execute(t, "-C", filepath.Join(dir, "missing"), "version")
	requireUsage(t, err)
	if wd, _ := os.Getwd(); wd != start {
		t.Errorf("a failed -C moved to %s", wd)
	}

	if _, err := execute(t, "-C", dir, "version"); err != nil {
		t.Fatal(err)
	}
	if wd, _ := os.Getwd(); wd != dir {
		t.Errorf("working directory = %s, want %s", wd, dir)
	}
}

const twoSites = `[frappe]
version = "15"
database = "mariadb"

[apps.frappe]
url = "https://github.com/frappe/frappe"
branch = "version-15"

[[sites]]
name = "one.localhost"
default = true
apps = ["frappe"]

[[sites]]
name = "two.localhost"
apps = ["frappe"]
`

func newBench(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "weg.toml"), []byte(twoSites), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func requireSites(t *testing.T, out string) {
	t.Helper()
	for _, name := range []string{"one.localhost", "two.localhost"} {
		if !strings.Contains(out, name+"\n") {
			t.Errorf("completion %q lacks %s", out, name)
		}
	}
	if !strings.Contains(out, ":4\n") {
		t.Errorf("completion %q does not turn off file completion", out)
	}
}

func TestSiteCompletionInTheWorkingDirectory(t *testing.T) {
	t.Chdir(newBench(t))
	out, err := execute(t, cobra.ShellCompRequestCmd, "db", "query", "--site", "")
	if err != nil {
		t.Fatal(err)
	}
	requireSites(t, out.String())
}

func TestSiteCompletionFollowsChdir(t *testing.T) {
	t.Parallel()
	out, err := execute(t, cobra.ShellCompRequestCmd, "-C", newBench(t), "doc", "get", "--site", "")
	if err != nil {
		t.Fatal(err)
	}
	requireSites(t, out.String())
}

func TestSiteCompletionOutsideAProjectIsEmpty(t *testing.T) {
	t.Parallel()
	out, err := execute(t, cobra.ShellCompRequestCmd, "-C", t.TempDir(), "db", "query", "--site", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != ":4\n" {
		t.Errorf("completion = %q, want no names", out)
	}
}
