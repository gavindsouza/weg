package env

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gavindsouza/weg/internal/files/compose"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/services"
)

// benchToml names every kind of app: frappe with the profile's branch, a
// cloned app, a path app outside the bench and an excluded app. It keeps
// the legacy [bench] table weg init writes.
const benchToml = `[bench]
name = "bench"

[frappe]
version = "15"
database = "mariadb"

[apps.frappe]

[apps.erpnext]
url = "https://github.com/frappe/erpnext"
branch = "version-15"

[apps.mine]
path = "../mine"

[apps.hrms]
url = "https://github.com/frappe/hrms"
excluded = true

[[sites]]
name = "one.localhost"
default = true
apps = ["frappe", "erpnext", "mine", "hrms"]

[sites.config]
developer_mode = 1
host_name = "http://one.localhost:8000"

[[sites]]
name = "two.localhost"
`

// gitEnv keeps the host's git configuration out of every git the tests
// run, the probe's included.
var gitEnv = []string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}

// isolatedGit runs commands with gitEnv and records each argv.
type isolatedGit struct {
	run.Runner
	mu    sync.Mutex
	calls [][]string
}

func (g *isolatedGit) Run(ctx context.Context, c run.Cmd) error {
	g.mu.Lock()
	g.calls = append(g.calls, append([]string{c.Name}, c.Args...))
	g.mu.Unlock()
	c.Env = append(os.Environ(), gitEnv...)
	return g.Runner.Run(ctx, c)
}

func (g *isolatedGit) Output(ctx context.Context, c run.Cmd) ([]byte, error) {
	g.mu.Lock()
	g.calls = append(g.calls, append([]string{c.Name}, c.Args...))
	g.mu.Unlock()
	c.Env = append(os.Environ(), gitEnv...)
	return g.Runner.Output(ctx, c)
}

// newBench writes weg.toml into <tmp>/bench and opens it. It returns the
// bench and the physical temp directory.
func newBench(t *testing.T, toml string) (Bench, string) {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(tmp, "bench", "weg.toml"), toml)
	b, err := Open(filepath.Join(tmp, "bench"))
	if err != nil {
		t.Fatal(err)
	}
	return b, tmp
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// git runs git in dir with the host configuration shut out.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	env := append(os.Environ(), gitEnv...)
	env = append(env, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
	out, err := run.Exec{}.Output(context.Background(), run.Cmd{Name: "git", Args: args, Dir: dir, Env: env})
	if err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out))
}

// gitApp makes a repository on branch with one commit holding files and
// returns its commit.
func gitApp(t *testing.T, dir, branch string, files ...string) string {
	t.Helper()
	for _, f := range append([]string{"README"}, files...) {
		writeFile(t, filepath.Join(dir, f), f+"\n")
	}
	git(t, dir, "init", "-q", "-b", branch)
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	return git(t, dir, "rev-parse", "HEAD")
}

// satisfy brings the bench to everything its weg.toml describes, as a
// successful sync leaves it, and returns the state that sync records.
func satisfy(t *testing.T, b Bench, tmp string) *state.State {
	t.Helper()
	for _, d := range b.layoutDirs() {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(b.Project.Root, gitignorePath), b.gitignore())
	f, err := desiredDevbox(b)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Save(b.devboxPath()); err != nil {
		t.Fatal(err)
	}
	l := services.Paths(b.Project.Root, b.Dir)
	writeFile(t, l.MariaDBConf, myCnf)
	writeFile(t, l.RedisConf, redisConf(l))
	symlink(t, l.MariaDBConf, myCnfLink(l))
	if err = os.MkdirAll(l.Run, 0o755); err != nil {
		t.Fatal(err)
	}
	if err = compose.Write(l.Compose, services.Spec(b.Project.Root, b.Dir, b.Config)); err != nil {
		t.Fatal(err)
	}
	writeJSON(t, b.commonConfigPath(), commonConfig(b))

	commits := map[string]string{
		"frappe":  gitApp(t, b.appDir("frappe"), "version-15", "package.json"),
		"erpnext": gitApp(t, b.appDir("erpnext"), "version-15"),
	}
	mine := filepath.Join(tmp, "mine")
	writeFile(t, filepath.Join(mine, "mine", "__init__.py"), "")
	symlink(t, mine, b.appDir("mine"))
	commits["mine"] = "link:" + mine

	writeFile(t, b.appsTxtPath(), appsTxt(b))
	// uv writes version_info.
	writeFile(t, filepath.Join(b.Dir, "env", "pyvenv.cfg"), "home = /usr/bin\nversion_info = 3.11.9\n")
	writeJSON(t, b.siteConfigPath("one.localhost"), map[string]any{
		"db_name": "_abc", "developer_mode": 1, "host_name": "http://one.localhost:8000",
	})
	writeJSON(t, b.siteConfigPath("two.localhost"), map[string]any{"db_name": "_def"})
	return &state.State{
		Version:  state.Version,
		Frappe:   "15",
		Sites:    []string{"one.localhost", "two.localhost"},
		Apps:     []string{"frappe", "erpnext", "mine"},
		SiteApps: map[string][]string{"one.localhost": {"erpnext", "mine"}},
		Env: &state.Env{
			Python:        "3.11",
			Installed:     commits,
			NodeInstalled: map[string]string{"frappe": commits["frappe"]},
			Built:         commits,
		},
	}
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "    ")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(data)+"\n")
}

// compute runs Compute through isolated git and checks that every git
// call was read-only.
func compute(t *testing.T, b Bench, st *state.State) Plan {
	t.Helper()
	g := &isolatedGit{Runner: run.Exec{}}
	plan, err := Compute(context.Background(), g, b, st)
	if err != nil {
		t.Fatal(err)
	}
	readOnly := [][]string{{"symbolic-ref", "--short", "HEAD"}, {"rev-parse", "HEAD"}, {"status", "--porcelain"}}
	for _, c := range g.calls {
		if len(c) < 5 || c[0] != "git" || c[1] != "--no-optional-locks" || c[2] != "-C" ||
			!slices.ContainsFunc(readOnly, func(ro []string) bool { return slices.Equal(c[4:], ro) }) && !tagQuery(c[4:]) {
			t.Errorf("probe ran %q, not a read-only git command", c)
		}
	}
	return plan
}

// tagQuery reports whether args ask which tag of one name HEAD is at.
func tagQuery(args []string) bool {
	return len(args) == 4 && slices.Equal(args[:3], []string{"for-each-ref", "--points-at=HEAD", "--format=%(refname)"}) &&
		strings.HasPrefix(args[3], "refs/tags/")
}

func kinds(p Plan) []string {
	out := make([]string, len(p.Steps))
	for i, s := range p.Steps {
		out[i] = s.ID
	}
	return out
}
