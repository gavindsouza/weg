package services

import (
	"flag"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/files/compose"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
)

var update = flag.Bool("update", false, "rewrite golden files")

func specConfig() wegtoml.Config {
	var cfg wegtoml.Config
	cfg.Services.Web.Port = 8100
	cfg.Services.Workers = map[string]int{"all": 1, "long": 2}
	return cfg
}

func TestSpecGolden(t *testing.T) {
	data, err := compose.Encode(Spec("/bench", specConfig()))
	if err != nil {
		t.Fatal(err)
	}
	const golden = "testdata/spec.yaml"
	if *update {
		if err = os.WriteFile(golden, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(want) {
		t.Errorf("Spec differs from %s (run with -update to rewrite):\n%s", golden, data)
	}
	for _, bad := range []string{"is_tty", "is_interactive", "WEG_RUNNER"} {
		if strings.Contains(string(data), bad) {
			t.Errorf("spec contains %s", bad)
		}
	}
}

func TestSpecDefaults(t *testing.T) {
	spec := Spec("/b", wegtoml.Config{})
	names := slices.Sorted(func(yield func(string) bool) {
		for n := range spec.Processes {
			if !yield(n) {
				return
			}
		}
	})
	want := []string{"mariadb", "redis", "scheduler", "socketio", "watch", "web", "worker"}
	if !slices.Equal(names, want) {
		t.Fatalf("processes = %v, want %v", names, want)
	}
	if got := spec.Processes["web"].Command; !strings.HasSuffix(got, "frappe serve --port 8000") {
		t.Errorf("web command = %q, want the default port 8000", got)
	}
	if env := spec.Processes["socketio"].Environment; !slices.Contains(env, "PORT=9000") {
		t.Errorf("socketio environment = %v, want PORT=9000", env)
	}
	if got := spec.Processes["worker"].Command; !strings.HasSuffix(got, "worker --queue short,default,long") {
		t.Errorf("worker command = %q", got)
	}
	// Every app service waits for both databases, so ordered shutdown
	// stops it before them.
	for _, name := range AppServices(wegtoml.Config{}) {
		deps := spec.Processes[name].DependsOn
		if _, ok := deps["mariadb"]; !ok {
			t.Errorf("%s does not depend on mariadb", name)
		}
		if _, ok := deps["redis"]; !ok {
			t.Errorf("%s does not depend on redis", name)
		}
	}
}

func TestAppServices(t *testing.T) {
	got := AppServices(specConfig())
	want := []string{"web", "socketio", "worker", "worker_long_1", "worker_long_2", "scheduler", "watch"}
	if !slices.Equal(got, want) {
		t.Errorf("AppServices = %v, want %v", got, want)
	}
}

func TestDatabaseServicesAreInTheSpec(t *testing.T) {
	spec := Spec("/b", wegtoml.Config{})
	got := DatabaseServices()
	if !slices.Equal(got, []string{"mariadb", "redis"}) {
		t.Errorf("DatabaseServices = %v", got)
	}
	for _, name := range got {
		if _, ok := spec.Processes[name]; !ok {
			t.Errorf("%s is not a process of the spec", name)
		}
	}
}

func TestShellCommand(t *testing.T) {
	tests := []struct {
		argv []string
		want string
	}{
		{[]string{"sleep", "300"}, "exec sleep 300"},
		{[]string{"/a b/python", "-m", "x"}, "exec '/a b/python' -m x"},
		{[]string{"echo", "it's", "$HOME", ""}, `exec echo 'it'\''s' '$HOME' ''`},
		{[]string{"--log-error=/x/y.log", "a,b:c@d"}, "exec --log-error=/x/y.log a,b:c@d"},
	}
	for _, tt := range tests {
		if got := shellCommand(tt.argv...); got != tt.want {
			t.Errorf("shellCommand(%q) = %q, want %q", tt.argv, got, tt.want)
		}
	}
}

func TestPaths(t *testing.T) {
	l := Paths("/b")
	for got, want := range map[string]string{
		l.Run:            "/b/.weg/run",
		l.Logs:           "/b/.weg/run/logs",
		l.Compose:        "/b/.weg/run/process-compose.yaml",
		l.Override:       "/b/process-compose.override.yaml",
		l.NoWatch:        "/b/.weg/run/no-watch.yaml",
		l.Output:         "/b/.weg/run/process-compose.out",
		l.PCLog:          "/b/.weg/run/process-compose.log",
		l.RedisSocket:    "/b/.devbox/virtenv/redis/redis.sock",
		l.RedisConf:      "/b/devbox.d/redis/redis.conf",
		l.MariaDBSocket:  "/b/.devbox/virtenv/mariadb/run/mysql.sock",
		l.MariaDBConf:    "/b/devbox.d/mariadb/my.cnf",
		l.MariaDBLog:     "/b/.devbox/virtenv/mariadb/run/mysql.log",
		l.logFile("web"): "/b/.weg/run/logs/web.log",
	} {
		if got != want {
			t.Errorf("path %q, want %q", got, want)
		}
	}
}

// Every process that runs Frappe code names its bench in
// FRAPPE_BENCH_ROOT. Frappe otherwise takes the bench from where its
// package really lives, so with frappe linked by path from another bench,
// socketio read that bench's ports and the scheduler took its lock.
func TestSpecNamesTheBenchRoot(t *testing.T) {
	spec := Spec("/bench", specConfig())
	for _, name := range AppServices(specConfig()) {
		if !slices.Contains(spec.Processes[name].Environment, "FRAPPE_BENCH_ROOT=/bench") {
			t.Errorf("%s environment = %q, want FRAPPE_BENCH_ROOT=/bench", name, spec.Processes[name].Environment)
		}
	}
}
