package env

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/services"
)

var update = flag.Bool("update", false, "rewrite golden files")

// golden compares the plan's JSON and text with testdata/<name>.json and
// .txt, after replacing the temp directory with $TMP.
func golden(t *testing.T, name string, p Plan, tmp string) {
	t.Helper()
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	var text bytes.Buffer
	if err = p.RenderText(&text, false); err != nil {
		t.Fatal(err)
	}
	for ext, got := range map[string]string{".json": string(data) + "\n", ".txt": text.String()} {
		got = strings.ReplaceAll(got, tmp, "$TMP")
		path := filepath.Join("testdata", name+ext)
		if *update {
			writeFile(t, path, got)
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s differs (run with -update to rewrite):\n%s", path, got)
		}
	}
}

func TestEmptyBenchPlansEverythingInOrder(t *testing.T) {
	b, tmp := newBench(t, benchToml)
	// No app is a checkout yet, so no git command may run.
	plan, err := Compute(context.Background(), &run.Fake{}, b, &state.State{Version: state.Version})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"layout", "devbox", "service-config", "compose", "common-config",
		"fetch-app:frappe", "fetch-app:erpnext", "fetch-app:mine",
		"apps-txt", "python-env",
		"python-install:frappe", "python-install:erpnext", "python-install:mine",
		"node-install:frappe", "node-install:erpnext", "node-install:mine",
		"build", "start-db",
		"new-site:one.localhost", "site-config:one.localhost", "install-apps:one.localhost",
		"new-site:two.localhost",
	}
	if got := kinds(plan); !slices.Equal(got, want) {
		t.Errorf("steps =\n%q\nwant\n%q", got, want)
	}
	golden(t, "empty", plan, tmp)
}

func TestSatisfiedBenchPlansNothing(t *testing.T) {
	b, tmp := newBench(t, benchToml)
	st := satisfy(t, b, tmp)
	plan := compute(t, b, st)
	if !plan.Empty() || len(plan.Steps) != 0 || len(plan.Kept) != 0 {
		t.Fatalf("a satisfied bench planned %q, kept %+v", kinds(plan), plan.Kept)
	}
	var text bytes.Buffer
	if err := plan.RenderText(&text, false); err != nil || text.Len() != 0 {
		t.Errorf("an empty plan rendered %q, %v", text.String(), err)
	}
}

func TestRemovedSiteIsKeptUntilDropped(t *testing.T) {
	b, tmp := newBench(t, benchToml)
	st := satisfy(t, b, tmp)
	st.Sites = append(st.Sites, "old.localhost")
	st.SiteApps["old.localhost"] = []string{"erpnext"}
	plan := compute(t, b, st)
	if !plan.Empty() {
		t.Errorf("a removed site planned %q", kinds(plan))
	}
	want := []Kept{{Kind: KeptSite, Name: "old.localhost", Command: "weg site drop old.localhost"}}
	if !slices.Equal(plan.Kept, want) {
		t.Errorf("kept = %+v, want %+v", plan.Kept, want)
	}

	// weg site drop forgets the site; nothing is kept afterwards.
	st.ForgetSite("old.localhost")
	if plan = compute(t, b, st); len(plan.Kept) != 0 {
		t.Errorf("a dropped site is still kept: %+v", plan.Kept)
	}
}

func TestRemovedAppIsKept(t *testing.T) {
	b, tmp := newBench(t, benchToml)
	st := satisfy(t, b, tmp)
	st.Apps = append(st.Apps, "payments")
	st.SiteApps["one.localhost"] = append(st.SiteApps["one.localhost"], "insights")
	st.SiteApps["two.localhost"] = []string{"erpnext"}
	plan := compute(t, b, st)
	uninstall := "weg site uninstall-app "
	want := []Kept{
		{Kind: KeptApp, Name: "payments", Command: "weg remove payments"},
		{Kind: KeptSiteApp, Name: "insights", Site: "one.localhost", Command: uninstall + "one.localhost insights"},
		{Kind: KeptSiteApp, Name: "erpnext", Site: "two.localhost", Command: uninstall + "two.localhost erpnext"},
	}
	if !slices.Equal(plan.Kept, want) {
		t.Errorf("kept =\n%+v\nwant\n%+v", plan.Kept, want)
	}
	if !plan.Empty() {
		t.Errorf("a removed app planned %q", kinds(plan))
	}
}

func TestExcludedAppIsSkipped(t *testing.T) {
	b, tmp := newBench(t, benchToml)
	st := satisfy(t, b, tmp)
	plan := compute(t, b, st)
	for _, s := range plan.Steps {
		if s.Target == "hrms" {
			t.Errorf("excluded app planned %s", s.ID)
		}
	}
	if strings.Contains(appsTxt(b), "hrms") {
		t.Errorf("apps.txt lists the excluded app:\n%s", appsTxt(b))
	}
	if !slices.Contains(b.Apps, "hrms") || slices.Contains(b.included(), "hrms") {
		t.Errorf("Apps = %v, included = %v", b.Apps, b.included())
	}
}

func TestChangedBenchPlansOnlyWhatChanged(t *testing.T) {
	b, tmp := newBench(t, benchToml)
	st := satisfy(t, b, tmp)
	// erpnext moves to another branch with an uncommitted edit, a site
	// config key changes and a configured app is not installed yet.
	git(t, b.appDir("erpnext"), "checkout", "-q", "-b", "develop")
	writeFile(t, filepath.Join(b.appDir("erpnext"), "README"), "edited\n")
	writeJSON(t, b.siteConfigPath("one.localhost"), map[string]any{"db_name": "_abc", "developer_mode": 0})
	st.SiteApps["one.localhost"] = []string{"erpnext"}
	st.Sites = append(st.Sites, "old.localhost")
	plan := compute(t, b, st)
	want := []string{
		"switch-app:erpnext", "python-install:erpnext", "node-install:erpnext", "build",
		"start-db", "site-config:one.localhost", "install-apps:one.localhost",
	}
	if got := kinds(plan); !slices.Equal(got, want) {
		t.Errorf("steps = %q, want %q", got, want)
	}
	golden(t, "changed", plan, tmp)
}

func TestNewCommitReinstalls(t *testing.T) {
	b, tmp := newBench(t, benchToml)
	st := satisfy(t, b, tmp)
	writeFile(t, filepath.Join(b.appDir("frappe"), "NEW"), "x\n")
	git(t, b.appDir("frappe"), "add", ".")
	git(t, b.appDir("frappe"), "commit", "-q", "-m", "next")
	plan := compute(t, b, st)
	want := []string{"python-install:frappe", "node-install:frappe", "build"}
	if got := kinds(plan); !slices.Equal(got, want) {
		t.Errorf("steps = %q, want %q", got, want)
	}
	if r := plan.Steps[0].Reason; !strings.HasPrefix(r, "installed at ") {
		t.Errorf("reason = %q", r)
	}
}

func TestOtherPythonRebuildsTheEnvironment(t *testing.T) {
	b, tmp := newBench(t, benchToml)
	st := satisfy(t, b, tmp)
	// venv writes "version"; this one is 3.10, not v15's 3.11.
	writeFile(t, filepath.Join(b.Dir, "env", "pyvenv.cfg"), "home = /usr/bin\nversion = 3.10.12\n")
	plan := compute(t, b, st)
	want := []string{"python-env", "python-install:frappe", "python-install:erpnext", "python-install:mine"}
	if got := kinds(plan); !slices.Equal(got, want) {
		t.Errorf("steps = %q, want %q", got, want)
	}
	if r := plan.Steps[0].Reason; r != "env/ has Python 3.10, Frappe v15 needs 3.11" {
		t.Errorf("reason = %q", r)
	}
}

func TestVersionMismatchIsFlagged(t *testing.T) {
	b, tmp := newBench(t, strings.Replace(benchToml, `version = "15"`, `version = "16"`, 1))
	st := satisfy(t, b, tmp)
	st.Sites = append(st.Sites, "old.localhost")
	plan := compute(t, b, st)
	vc := plan.VersionChange
	if vc == nil || vc.From != "15" || vc.To != "16" {
		t.Fatalf("version change = %+v, want 15 to 16", vc)
	}
	if len(plan.Steps) != 0 || plan.Empty() {
		t.Errorf("a version change planned %q, empty %v", kinds(plan), plan.Empty())
	}
	want := []string{
		"stop-app-services", "backup:one.localhost", "backup:two.localhost", "switch:frappe", "switch:erpnext",
		"python-env", "node:frappe", "node:erpnext", "build", "check-services",
		"migrate:one.localhost", "migrate:two.localhost", "start",
	}
	if got := stepIDs(vc.Steps); !slices.Equal(got, want) {
		t.Errorf("version change steps = %q, want %q", got, want)
	}
	golden(t, "version-change", plan, tmp)
}

func TestVersionChangeLeavesOutTheStepsAlreadyDone(t *testing.T) {
	b, tmp := newBench(t, strings.Replace(benchToml, `version = "15"`, `version = "16"`, 1))
	st := satisfy(t, b, tmp)
	st.VersionChange = &state.VersionChange{From: "15", To: "16", Done: []string{
		"stop-app-services", "backup:one.localhost", "backup:two.localhost", "switch:frappe", "switch:erpnext",
		"python-env", "node:frappe", "node:erpnext", "build", "check-services", "migrate:one.localhost",
	}}
	want := []string{"migrate:two.localhost", "start"}
	if got := stepIDs(compute(t, b, st).VersionChange.Steps); !slices.Equal(got, want) {
		t.Errorf("steps after a run killed in migrate = %q, want %q", got, want)
	}
	// A completed record of an earlier change does not count.
	st.VersionChange = &state.VersionChange{From: "14", To: "15", Completed: true, Done: []string{"python-env"}}
	if got := compute(t, b, st).VersionChange.Steps; len(got) != 13 {
		t.Errorf("a record of another change left %d steps, want all 13", len(got))
	}
}

func stepIDs(steps []Step) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = s.ID
	}
	return out
}

func TestDatabaseKeysInSiteConfigAreRefused(t *testing.T) {
	b, _ := newBench(t, strings.Replace(benchToml, "developer_mode = 1", "db_name = \"mine\"", 1))
	_, err := Compute(context.Background(), &run.Fake{}, b, nil)
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeConfig || !strings.Contains(e.Message, `"db_name"`) {
		t.Fatalf("err = %v, want a config error naming db_name", err)
	}
}

func TestDesiredServiceConfigsAreTheLegacyFiles(t *testing.T) {
	b, _ := newBench(t, benchToml)
	l := services.Paths(b.Project.Root, b.Dir)
	sock := filepath.Join(b.Dir, ".devbox", "virtenv", "redis", "redis.sock")
	for _, want := range []string{
		"port 0\n", "unixsocket " + sock + "\n", "unixsocketperm 770\n",
		"dir " + filepath.Dir(sock) + "\n", "save \"\"\n",
	} {
		if !strings.Contains(redisConf(l), want) {
			t.Errorf("redis.conf lacks %q", want)
		}
	}
	if !strings.Contains(myCnf, "[mariadbd]\nskip-networking\n") {
		t.Errorf("my.cnf = %q", myCnf)
	}
	cfg := commonConfig(b)
	if cfg["redis_queue"] != "unix://"+sock+"?db=1" || cfg["webserver_port"] != 8000 ||
		cfg["socketio_port"] != 9000 || cfg["developer_mode"] != 1 {
		t.Errorf("common config = %v", cfg)
	}
}

// Frappe 16's mysqlclient compiles against MariaDB Connector/C: a v16
// bench's devbox.json gets pkg-config, the connector with its dev output
// and the PKG_CONFIG_PATH that finds it. A v15 bench gets none of them.
func TestDesiredDevboxHasWhatMysqlclientBuildsWith(t *testing.T) {
	for _, tt := range []struct {
		version string
		want    bool
	}{{"15", false}, {"16", true}} {
		b, _ := newBench(t, strings.Replace(benchToml, `version = "15"`, `version = "`+tt.version+`"`, 1))
		f, err := desiredDevbox(b)
		if err != nil {
			t.Fatal(err)
		}
		data, err := f.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Env      map[string]string          `json:"env"`
			Packages map[string]json.RawMessage `json:"packages"`
		}
		if err = json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		lib := strings.Join(strings.Fields(string(got.Packages["libmysqlclient"])), "")
		has := map[string]bool{
			"pkg-config":      string(got.Packages["pkg-config"]) == `"latest"`,
			"libmysqlclient":  lib == `{"version":"latest","outputs":["out","dev"]}`,
			"PKG_CONFIG_PATH": got.Env["PKG_CONFIG_PATH"] == pkgConfigPath,
		}
		for what, ok := range has {
			if ok != tt.want {
				t.Errorf("v%s devbox.json has %s = %v, want %v:\n%s", tt.version, what, ok, tt.want, data)
			}
		}
	}
}

// Legacy weg new pinned mariadb@10.11 on every bench, above the v15
// profile's 10.6, and MariaDB cannot start on a data directory a newer
// release wrote. A pin at or above the profile's is left alone; an older
// one is raised to it.
func TestDevboxNeverDowngradesMariaDB(t *testing.T) {
	for _, tt := range []struct {
		pin, want string
		planned   bool
	}{
		{`"10.11"`, "10.11", false},
		{`{"version": "11.4"}`, "11.4", false},
		{`"latest"`, "latest", false},
		{`"10.6"`, "10.6", false},
		{`"10.5"`, "10.6", true},
	} {
		b, tmp := newBench(t, benchToml)
		st := satisfy(t, b, tmp)
		f, err := desiredDevbox(b)
		if err != nil {
			t.Fatal(err)
		}
		data, err := f.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]map[string]json.RawMessage
		if err = json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		doc["packages"]["mariadb"] = json.RawMessage(tt.pin)
		on, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		on = append(on, '\n')
		writeFile(t, b.devboxPath(), string(on))

		plan := compute(t, b, st)
		if got := slices.Contains(kinds(plan), "devbox"); got != tt.planned {
			t.Errorf("mariadb %s: devbox planned = %v, want %v (%q)", tt.pin, got, tt.planned, kinds(plan))
		}
		if f, err = desiredDevbox(b); err != nil {
			t.Fatal(err)
		}
		got, _, err := f.Package("mariadb")
		if err != nil || got != tt.want {
			t.Errorf("mariadb %s: desired pin = %q, %v, want %q", tt.pin, got, err, tt.want)
		}
		if !tt.planned && !f.Equal(on) {
			t.Errorf("mariadb %s: desired devbox.json differs from the file on disk", tt.pin)
		}
	}
}
