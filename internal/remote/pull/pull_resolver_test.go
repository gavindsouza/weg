package pull

import (
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/run"
)

// A pull run from a directory inside the export finds the export above it
// and does what the same pull run at the export's root does: the same git
// commands, the same events, the same commits (for a history pull the same
// replayed commits and a reconcile commit with the same author, message and
// files) and the same files left behind. Only the wall-clock last_sync, and
// the commit it lands in, may differ.
func TestPullFromASubdirectory(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts PullOptions
	}{
		{"history", PullOptions{}},
		{"snapshot", PullOptions{Message: "sync from the site"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GIT_AUTHOR_DATE", fixedGitDate)
			t.Setenv("GIT_COMMITTER_DATE", fixedGitDate)
			s := newSequence(t)
			s.clone(CloneOptions{})
			cloneHead := gitRun(t, s.dir, "rev-parse", "HEAD")
			script := gitRun(t, s.dir, "ls-files", "--", "*/server_script/calc.json")
			if script == "" {
				t.Fatal("the clone holds no calc.json")
			}
			atRoot, inSub := copyTree(t, s.dir), copyTree(t, s.dir)
			s.change()

			rootRun := pullFrom(t, atRoot, atRoot, tc.opts)
			subRun := pullFrom(t, inSub, filepath.Join(inSub, filepath.Dir(script)), tc.opts)

			code := strings.TrimSuffix(script, ".json") + ".py"
			if got := gitRun(t, inSub, "show", "HEAD:"+code); got != "x = 3" {
				t.Fatalf("the pull from the subdirectory committed %s as:\n%s", code, got)
			}
			for _, args := range [][]string{
				{"log", "--format=%H %an <%ae> %ad %s", cloneHead + "..HEAD^"},
				{"show", "-s", "--format=%an <%ae> %ad%n%cn <%ce> %cd%n%B", "HEAD"},
				{"diff-tree", "-r", "--name-status", "HEAD^", "HEAD"},
			} {
				want, got := gitRun(t, atRoot, args...), gitRun(t, inSub, args...)
				if got != want {
					t.Errorf("git %s from the subdirectory:\n%s\nfrom the root:\n%s",
						strings.Join(args, " "), got, want)
				}
			}
			for _, part := range slices.Sorted(maps.Keys(rootRun)) {
				if subRun[part] != rootRun[part] {
					t.Errorf("%s from the subdirectory:\n%s\nfrom the root:\n%s", part, subRun[part], rootRun[part])
				}
			}
		})
	}
}

// lastSync matches the wall-clock value of last_sync in site.toml.
var lastSync = regexp.MustCompile(`last_sync = [^\\]*`)

// pullFrom pulls with opts, with cwd as the current directory, into the
// export at root and returns what the pull did and left: its git commands, its events and
// the export's state, with the new HEAD, the site.toml it commits and
// last_sync made stable.
func pullFrom(t *testing.T, root, cwd string, opts PullOptions) map[string]string {
	t.Helper()
	t.Chdir(cwd)
	git := &argvRecorder{Runner: run.Exec{}}
	events := &recorder{}
	opts.Events, opts.Runner = events, git
	if _, err := Pull(t.Context(), opts); err != nil {
		t.Fatalf("pull from %s: %v", cwd, err)
	}
	state := exportState(t, root)
	state["argv"] = strings.Join(git.argv, "\n")
	state["events"] = strings.Join(lines(events), "\n")
	stable := strings.NewReplacer(
		gitRun(t, root, "rev-parse", "HEAD"), "<pull-head>",
		gitRun(t, root, "rev-parse", "HEAD:.weg/site.toml"), "<site.toml>",
	)
	for part, v := range state {
		state[part] = lastSync.ReplaceAllString(stable.Replace(v), "last_sync = <now>")
	}
	return state
}
