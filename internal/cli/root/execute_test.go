package root

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	clishell "github.com/gavindsouza/weg/internal/cli/shell"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

func TestSplitGlobals(t *testing.T) {
	t.Parallel()
	w := strings.Fields
	tests := []struct {
		args, prefix, rest string
	}{
		{"-C x bench -C y", "-C x", "bench -C y"},
		{"--chdir=x -q -vv bench list-apps", "--chdir=x -q -vv", "bench list-apps"},
		{"-Cx bench", "-Cx", "bench"},
		{"-C=x --quiet --chdir y bench", "-C=x --quiet --chdir y", "bench"},
		{"-qC x bench", "-qC x", "bench"},
		{"-h", "", "-h"},
		{"--version", "", "--version"},
		{"-q --help", "-q", "--help"},
		{"-- bench", "", "-- bench"},
		{"remote pull --dry-run", "", "remote pull --dry-run"},
		{"-o json version", "", "-o json version"},
		{"-é bench", "", "-é bench"},
		{"", "", ""},
	}
	for _, tt := range tests {
		cmd, _ := newRoot(t)
		prefix, rest, err := splitGlobals(cmd.PersistentFlags(), w(tt.args))
		if err != nil {
			t.Errorf("%q: %v", tt.args, err)
			continue
		}
		if !slices.Equal(prefix, w(tt.prefix)) || !slices.Equal(rest, w(tt.rest)) {
			t.Errorf("%q: prefix %q rest %q, want %q %q", tt.args, prefix, rest, tt.prefix, tt.rest)
		}
		if rest == nil {
			t.Errorf("%q: rest is nil, which makes cobra read os.Args", tt.args)
		}
	}
}

func TestSplitGlobalsMissingValueIsUsage(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"-C"}, {"-q", "--chdir"}} {
		cmd, _ := newRoot(t)
		_, _, err := splitGlobals(cmd.PersistentFlags(), args)
		requireUsage(t, err)
	}
}

func TestExecuteAppliesGlobalsBeforeBench(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	cmd, _ := newRoot(t)
	var got []string
	for _, c := range cmd.Commands() {
		if c.Name() == "bench" {
			c.RunE = func(_ *cobra.Command, args []string) error {
				got = args
				return nil
			}
		}
	}
	if _, err := Execute(cmd, []string{"-C", dir, "-q", "bench", "-C", "y", "list-apps"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"-C", "y", "list-apps"}; !slices.Equal(got, want) {
		t.Errorf("bench args = %q, want %q", got, want)
	}
	if wd, _ := os.Getwd(); wd != dir {
		t.Errorf("working directory = %s, want %s", wd, dir)
	}
}

func TestExecuteBadGlobalIsUsage(t *testing.T) {
	t.Parallel()
	cmd, _ := newRoot(t)
	_, err := Execute(cmd, []string{"--quiet=maybe", "version"})
	requireUsage(t, err)
}

// runCall executes args on a root whose call command records its options
// instead of calling.
func runCall(t *testing.T, args ...string) *clishell.CallOptions {
	t.Helper()
	ios, _, _, _ := iostreams.Test()
	f := &cmdutil.Factory{
		IOStreams: ios, Runner: &run.Fake{}, Profile: compat.Lookup,
		Getenv: func(string) string { return "" },
	}
	cmd := NewCmdRoot(f)
	for _, c := range cmd.Commands() {
		if c.Name() == "call" {
			cmd.RemoveCommand(c)
		}
	}
	var opts *clishell.CallOptions
	cmd.AddCommand(clishell.NewCmdCall(f, func(o *clishell.CallOptions) error {
		opts = o
		return nil
	}))
	if _, err := Execute(cmd, args); err != nil {
		t.Fatalf("%q: %v", args, err)
	}
	if opts == nil {
		t.Fatalf("%q: call did not run", args)
	}
	return opts
}

func TestVerboseTurnsOnDebug(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"-v", "call", "frappe.ping"},
		{"-vv", "call", "frappe.ping"},
		{"--verbose", "call", "frappe.ping"},
		{"call", "frappe.ping", "-v"},
	} {
		if !runCall(t, args...).Flags.Debug {
			t.Errorf("%q: debug is off", args)
		}
	}
	if runCall(t, "call", "frappe.ping").Flags.Debug {
		t.Error("debug is on without -v")
	}
}
