package frappe

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/run"
)

func TestBenchArgs(t *testing.T) {
	tests := []struct {
		name string
		site string
		args []string
		want []string
	}{
		{"site command gets the site", "s1", []string{"migrate"}, []string{"frappe", "--site", "s1", "migrate"}},
		{
			"site command keeps its arguments", "s1",
			[]string{"execute", "frappe.ping", "--kwargs", "{}"},
			[]string{"frappe", "--site", "s1", "execute", "frappe.ping", "--kwargs", "{}"},
		},
		{
			"an explicit --site wins", "s1",
			[]string{"migrate", "--site", "s2"},
			[]string{"frappe", "migrate", "--site", "s2"},
		},
		{
			"an explicit --site= wins", "s1",
			[]string{"console", "--site=s2"},
			[]string{"frappe", "console", "--site=s2"},
		},
		{"no site leaves the group only", "", []string{"migrate"}, []string{"frappe", "migrate"}},
		{"other commands get the group", "s1", []string{"build"}, []string{"frappe", "build"}},
		{"frappe stays as it is", "s1", []string{"frappe", "--version"}, []string{"frappe", "--version"}},
		{"get-frappe helpers stay as they are", "s1", []string{"get-frappe-commands"}, []string{"get-frappe-commands"}},
		{
			"a leading flag gets the group", "s1",
			[]string{"--site", "s2", "migrate"},
			[]string{"frappe", "--site", "s2", "migrate"},
		},
		{"no arguments", "s1", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := BenchArgs(tt.site, tt.args); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("BenchArgs(%q, %q) = %q, want %q", tt.site, tt.args, got, tt.want)
			}
		})
	}
}

// envValue returns the last value of key in env.
func envValue(env []string, key string) (string, bool) {
	value, found := "", false
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			value, found = v, true
		}
	}
	return value, found
}

func TestBenchCommandBehindDevbox(t *testing.T) {
	dir := benchLayout(t, benchToml)
	writeFile(t, filepath.Join(dir, "devbox.json"), "{}\n", 0o644)
	cache := t.TempDir()
	args := []string{"frappe", "--admin-password=pa$$  w`x`", "build"}
	cmd, err := BenchCommand(cache, dir, args)
	if err != nil {
		t.Fatal(err)
	}
	helper, err := InstallHelper(cache)
	if err != nil {
		t.Fatal(err)
	}
	argv := append([]string{cmd.Name}, cmd.Args...)
	want := []string{"devbox", "run", "-c", dir, "--", filepath.Join(dir, "env", "bin", "python"), helper}
	if !reflect.DeepEqual(argv, want) {
		t.Errorf("argv = %q, want %q", argv, want)
	}
	if cmd.Dir != filepath.Join(dir, "sites") {
		t.Errorf("dir = %s, want the sites directory", cmd.Dir)
	}
	raw, ok := envValue(cmd.Env, frappeArgvEnv)
	if !ok {
		t.Fatalf("no %s in the environment", frappeArgvEnv)
	}
	var launch []string
	if err := json.Unmarshal([]byte(raw), &launch); err != nil {
		t.Fatal(err)
	}
	if wantLaunch := append([]string{filepath.Join(dir, "sites")}, args...); !reflect.DeepEqual(launch, wantLaunch) {
		t.Errorf("launch = %q, want %q", launch, wantLaunch)
	}
	for _, a := range argv {
		if strings.ContainsAny(a, "$`") {
			t.Errorf("argument %q reaches devbox's evaluation", a)
		}
	}
}

// Frappe takes its bench from FRAPPE_BENCH_ROOT, else from where its
// package really lives, which for a frappe linked by path is another bench.
func TestBenchCommandNamesTheBenchRoot(t *testing.T) {
	f := newHelperFixture(t, "")
	cmd, err := BenchCommand(t.TempDir(), f.dir, []string{"frappe", "build"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cmd.Env, "FRAPPE_BENCH_ROOT="+f.dir) {
		t.Errorf("env lacks FRAPPE_BENCH_ROOT=%s", f.dir)
	}
}

func TestBenchCommandRunsBenchHelperFromSites(t *testing.T) {
	f := newHelperFixture(t, "")
	out := filepath.Join(t.TempDir(), "bench.json")
	t.Setenv("WEG_STUB_BENCH_OUT", out)
	args := []string{"frappe", "--admin-password=pa$$  w`x`", "build"}
	cmd, err := BenchCommand(t.TempDir(), f.dir, args)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Name != filepath.Join(f.dir, "env", "bin", "python") {
		t.Errorf("name = %s, want the bench python with no wrapper", cmd.Name)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if runErr := (run.Exec{}).Run(context.Background(), cmd); runErr != nil {
		t.Fatalf("%v: %s", runErr, stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var seen struct {
		Argv []string `json:"argv"`
		Cwd  string   `json:"cwd"`
		Left bool     `json:"launch_env_left"`
	}
	if err := json.Unmarshal(data, &seen); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(seen.Argv, args) || seen.Cwd != filepath.Join(f.dir, "sites") || seen.Left {
		t.Errorf("bench helper saw %+v", seen)
	}
}

func TestEnvCommandWithoutWrapperRunsDirectly(t *testing.T) {
	cwd := t.TempDir()
	cmd, err := EnvCommand(t.TempDir(), Bench{Dir: cwd}, []string{"node", "--version"}, cwd, []string{"A=1"})
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Name != "node" || !reflect.DeepEqual(cmd.Args, []string{"--version"}) || cmd.Dir != cwd {
		t.Errorf("cmd = %+v", cmd)
	}
	if v, _ := envValue(cmd.Env, "A"); v != "1" {
		t.Errorf("A = %q, want 1", v)
	}
	if _, err := EnvCommand("", Bench{}, nil, cwd, nil); err == nil {
		t.Error("an empty argv must be refused")
	}
}

func TestEnvCommandBehindWrapperExecsInCwd(t *testing.T) {
	f := newHelperFixture(t, "")
	b := Bench{Dir: f.dir, Wrapper: []string{"sh", "-c", `cd / && exec "$@"`, "sh"}}
	cwd := physicalTempDir(t)
	argv := []string{"sh", "-c", `pwd; printf '%s\n' "$1" "$WEG_TEST_EXTRA"`, "sh", "a $b `c`"}
	cmd, err := EnvCommand(t.TempDir(), b, argv, cwd, []string{"WEG_TEST_EXTRA=yes"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cmd.Args[:3], b.Wrapper[1:]) || cmd.Args[3] != b.Python() {
		t.Errorf("args = %q, want the wrapper, then the bench python", cmd.Args)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := (run.Exec{}).Run(context.Background(), cmd); err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	if want := cwd + "\na $b `c`\nyes\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}
