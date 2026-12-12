package root

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// visiblePaths returns the path below the root of every command a user can
// see, such as "site new", without help and the hidden completion hooks.
func visiblePaths(c *cobra.Command, prefix string) []string {
	var paths []string
	for _, sub := range c.Commands() {
		if sub.Hidden || sub.Name() == "help" {
			continue
		}
		p := strings.TrimSpace(prefix + " " + sub.Name())
		paths = append(paths, p)
		paths = append(paths, visiblePaths(sub, p)...)
	}
	return paths
}

// TestEveryCommandHasAHelpGolden fails for a command whose help no
// acceptance script compares with a golden file, so a new command cannot
// land without one.
func TestEveryCommandHasAHelpGolden(t *testing.T) {
	t.Parallel()
	cmd, _ := newRoot(t)

	files, err := filepath.Glob("../../../acceptance/testdata/script/help_*.txtar")
	if err != nil || len(files) == 0 {
		t.Fatalf("no help scripts found: %v", err)
	}
	var scripts strings.Builder
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		scripts.Write(b)
		scripts.WriteByte('\n')
	}

	covered := func(path string) bool {
		re := regexp.MustCompile(`(?m)^exec weg ` + regexp.QuoteMeta(path) + ` --help\ncmp stdout \S+\.golden$`)
		return re.MatchString(scripts.String())
	}
	if !regexp.MustCompile(`(?m)^exec weg --help\ncmp stdout \S+\.golden$`).MatchString(scripts.String()) {
		t.Error("the root has no help golden")
	}
	for _, p := range visiblePaths(cmd, "") {
		if !covered(p) {
			t.Errorf("weg %s has no help golden: add `exec weg %s --help` and `cmp stdout` to a help_*.txtar script", p, p)
		}
	}
}

// knownSurfaceDifferences pins where the commands differ from the design
// proposal's command surface, each with its reason.
var knownSurfaceDifferences = map[string]string{
	"site: extra install-app":   "the proposal's site list lacks it; it installs an app on a site",
	"site: extra uninstall-app": "the proposal's site list lacks it; remove points to it",
	"doc: missing rename":       "not built yet",
	"doc: missing schema":       "not built yet",
	"self: extra install-tools": "installs the pinned tools; self update is the next phase",
	"sync: missing --destroy":   "dropped by ADR 0025 item 7: sync never drops anything",
	"completion: shells":        "takes bash, zsh or fish",
	"self: missing update":      "next phase",
}

// proposalSurface is the design proposal's command list, one subcommand
// set per command that has them.
var proposalSurface = map[string][]string{
	"site":   {"new", "list", "use", "drop", "backup", "restore", "browse"},
	"doc":    {"get", "list", "new", "set", "delete", "rename", "schema"},
	"db":     {"query", "console"},
	"remote": {"login", "logout", "clone", "status", "pull", "sync", "push"},
	"self":   {"update"},
}

func TestSurfaceMatchesTheProposal(t *testing.T) {
	t.Parallel()
	cmd, _ := newRoot(t)

	var diffs []string
	// Top level, grouped as the root help shows them.
	for id, want := range wantGroups {
		var got []string
		for _, c := range cmd.Commands() {
			if c.GroupID == id && !c.Hidden {
				got = append(got, c.Name())
			}
		}
		slices.Sort(got)
		want = slices.Clone(want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("group %s: commands = %v, want %v", id, got, want)
		}
	}

	diffs = append(diffs, subcommandDifferences(t, cmd)...)

	if c, _, _ := cmd.Find([]string{"sync"}); c.Flags().Lookup("destroy") == nil {
		diffs = append(diffs, "sync: missing --destroy")
	}
	// The proposal lists completion without shells; it takes these three.
	if c, _, _ := cmd.Find([]string{"completion"}); !slices.Equal(c.ValidArgs, []string{"bash", "zsh", "fish"}) {
		t.Errorf("completion shells = %v, want bash, zsh, fish", c.ValidArgs)
	} else {
		diffs = append(diffs, "completion: shells")
	}

	slices.Sort(diffs)
	var want []string
	for k := range knownSurfaceDifferences {
		want = append(want, k)
	}
	slices.Sort(want)
	if !slices.Equal(diffs, want) {
		t.Errorf("differences from the proposal = %v\npinned (with reasons) = %v", diffs, want)
	}
}

// subcommandDifferences lists, per command in proposalSurface, the
// subcommands the proposal names but weg lacks and the ones weg adds.
func subcommandDifferences(t *testing.T, cmd *cobra.Command) []string {
	t.Helper()
	var diffs []string
	for parent, want := range proposalSurface {
		c, _, err := cmd.Find([]string{parent})
		if err != nil || c.Name() != parent {
			t.Fatalf("%s: not found: %v", parent, err)
		}
		have := map[string]bool{}
		for _, sub := range c.Commands() {
			if !sub.Hidden && sub.Name() != "help" {
				have[sub.Name()] = true
			}
		}
		for _, w := range want {
			if !have[w] {
				diffs = append(diffs, parent+": missing "+w)
			}
			delete(have, w)
		}
		for extra := range have {
			diffs = append(diffs, parent+": extra "+extra)
		}
	}

	return diffs
}
