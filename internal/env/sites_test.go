package env

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/run"
)

// sitesToml has two sites with comments around them and a root password.
const sitesToml = `# The bench of the site tests.
[frappe]
version = "15"
database = "mariadb"

[apps.erpnext]
url = "https://github.com/frappe/erpnext"
branch = "version-15"

# The first site.
[[sites]]
name = "one.localhost"
default = true
apps = ["erpnext"]

# The second site.
[[sites]]
name = "two.localhost" # dropped by the tests
apps = ["erpnext"]

# The services, after the sites.
[services.database]
root_password = "s3cret"
`

// sitesTomlWithoutTwo is sitesToml once two.localhost is dropped.
const sitesTomlWithoutTwo = `# The bench of the site tests.
[frappe]
version = "15"
database = "mariadb"

[apps.erpnext]
url = "https://github.com/frappe/erpnext"
branch = "version-15"

# The first site.
[[sites]]
name = "one.localhost"
default = true
apps = ["erpnext"]

# The services, after the sites.
[services.database]
root_password = "s3cret"
`

// backupTime names the backups the tests take.
var backupTime = time.Date(2026, 12, 8, 10, 15, 0, 0, time.FixedZone("CET", 3600))

const backupDir = ".weg/backups/two.localhost/20261208T091500Z"

// siteRunner answers every call from its Fake. A bench command it passes
// on first to onBench, with the arguments the helper hands Frappe, and it
// fails the one whose subcommand is fail.
type siteRunner struct {
	*run.Fake
	fail    string
	onBench func(args []string)
}

func (s *siteRunner) Run(ctx context.Context, c run.Cmd) error {
	args := benchArgs(c)
	if args != nil && s.onBench != nil {
		s.onBench(args)
	}
	if err := s.Fake.Run(ctx, c); err != nil {
		return err
	}
	if args != nil && s.fail != "" && slices.Contains(args, s.fail) {
		return &run.ExitError{Name: c.Name, Code: 1}
	}
	return nil
}

// benchArgs returns the Frappe arguments of a bench command, or nil.
func benchArgs(c run.Cmd) []string {
	for _, kv := range c.Env {
		if v, ok := strings.CutPrefix(kv, "WEG_FRAPPE_ARGV="); ok {
			var args []string
			if json.Unmarshal([]byte(v), &args) != nil {
				return []string{"bad WEG_FRAPPE_ARGV"}
			}
			return args[1:]
		}
	}
	return nil
}

// fakeBackup writes, for a backup call, the files Frappe's backup writes.
func fakeBackup(t *testing.T, withDatabase bool) func([]string) {
	t.Helper()
	return func(args []string) {
		if !slices.Contains(args, "backup") {
			return
		}
		for _, a := range args {
			dir, ok := strings.CutPrefix(a, "--backup-path=")
			if !ok {
				continue
			}
			names := []string{"20261208_101500-two_localhost-files.tar", "20261208_101500-two_localhost-private-files.tar"}
			if withDatabase {
				names = append(names, "20261208_101500-two_localhost-database.sql.gz")
			}
			for _, n := range names {
				writeFile(t, filepath.Join(dir, n), n)
			}
		}
	}
}

// siteBench writes sitesToml, both sites' site_config.json and a state
// that records both sites, and returns the bench and a runner whose
// database start succeeds.
func siteBench(t *testing.T) (Bench, *siteRunner) {
	t.Helper()
	b, _ := newBench(t, sitesToml)
	writeJSON(t, b.siteConfigPath("one.localhost"), map[string]any{"db_name": "_one"})
	writeJSON(t, b.siteConfigPath("two.localhost"), map[string]any{"db_name": "_two"})
	err := state.Update(b.Project.Root, func(st *state.State) error {
		st.Frappe = "15"
		st.Sites = []string{"one.localhost", "two.localhost"}
		st.SiteApps = map[string][]string{"one.localhost": {"erpnext"}, "two.localhost": {"erpnext"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f := &run.Fake{}
	f.Register(`process-compose version -U -u \S+$`, fakeVersion, 0)
	f.Register(`process-compose up -t=false -U -u \S+ -f \S+ --ordered-shutdown mariadb redis$`, "", 0)
	f.Register(`process-compose process list -o json -U -u \S+$`, fakeDBList, 0)
	f.Register(`/mariadb-admin --no-defaults -S \S+ ping$`, "", 0)
	f.Register(`/mariadb-admin --no-defaults -S \S+ -u root status$`, "", 0)
	f.Register(`/env/bin/python \S+$`, "", 0)
	return b, &siteRunner{Fake: f, onBench: fakeBackup(t, true)}
}

func siteOpts(t *testing.T) ApplyOptions {
	t.Helper()
	var progress bytes.Buffer
	opts := applyOpts(t, &progress)
	opts.Now = func() time.Time { return backupTime }
	return opts
}

// benchLines returns the bench commands r ran, as "bench <args>".
func benchLines(r *siteRunner, b Bench) []string {
	var out []string
	for _, l := range lines(r.Fake, b.Dir) {
		if strings.HasPrefix(l, "bench ") {
			out = append(out, l)
		}
	}
	return out
}

func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestBackupSiteWritesItsDirectoryAndReturnsTheRecord(t *testing.T) {
	b, r := siteBench(t)
	got, err := BackupSite(context.Background(), r, b, "two.localhost", siteOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	want := state.Backup{
		Dir:          backupDir,
		Database:     backupDir + "/20261208_101500-two_localhost-database.sql.gz",
		PublicFiles:  backupDir + "/20261208_101500-two_localhost-files.tar",
		PrivateFiles: backupDir + "/20261208_101500-two_localhost-private-files.tar",
		SiteConfig:   backupDir + "/site_config.json",
	}
	if got != want {
		t.Errorf("record = %+v\nwant     %+v", got, want)
	}
	copied := readBytes(t, filepath.Join(b.Dir, want.SiteConfig))
	if orig := readBytes(t, b.siteConfigPath("two.localhost")); !bytes.Equal(copied, orig) {
		t.Errorf("site_config.json copy = %q, want %q", copied, orig)
	}
	wantCalls := []string{"bench frappe --site two.localhost backup --with-files --backup-path=$B/" + backupDir}
	if g := benchLines(r, b); !slices.Equal(g, wantCalls) {
		t.Errorf("bench calls = %q, want %q", g, wantCalls)
	}
	all := lines(r.Fake, b.Dir)
	up := slices.IndexFunc(all, func(l string) bool { return strings.Contains(l, "process-compose up ") })
	backupAt := slices.IndexFunc(all, func(l string) bool {
		return strings.HasPrefix(l, "bench frappe --site two.localhost backup")
	})
	if up < 0 || backupAt < up {
		t.Errorf("the database was not started before the backup:\n%s", strings.Join(all, "\n"))
	}
}

func TestBackupSiteFailsWithoutADatabaseDump(t *testing.T) {
	b, r := siteBench(t)
	r.onBench = fakeBackup(t, false)
	_, err := BackupSite(context.Background(), r, b, "two.localhost", siteOpts(t))
	if err == nil || !strings.Contains(err.Error(), "holds no *-database.sql.gz") {
		t.Fatalf("BackupSite = %v, want the missing dump named", err)
	}
}

func TestBackupSiteRefusesAPathAsSiteName(t *testing.T) {
	b, r := siteBench(t)
	for _, site := range []string{"../two.localhost", ".", "a/b", ""} {
		if _, err := BackupSite(context.Background(), r, b, site, siteOpts(t)); err == nil {
			t.Errorf("BackupSite(%q) succeeded", site)
		}
	}
	if len(r.Calls()) != 0 {
		t.Errorf("ran %d commands for refused names", len(r.Calls()))
	}
}

func TestDropSiteBacksUpBeforeTheDrop(t *testing.T) {
	b, r := siteBench(t)
	backup, err := DropSite(context.Background(), r, b, "two.localhost", false, siteOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"bench frappe --site two.localhost backup --with-files --backup-path=$B/" + backupDir,
		"bench frappe drop-site two.localhost --db-root-username=root --db-root-password=s3cret --no-backup --force",
	}
	if g := benchLines(r, b); !slices.Equal(g, want) {
		t.Errorf("bench calls = %q, want %q", g, want)
	}
	if backup.Dir != backupDir {
		t.Errorf("backup dir = %q, want %q", backup.Dir, backupDir)
	}
}

func TestFailedDropLeavesConfigAndStateUntouched(t *testing.T) {
	b, r := siteBench(t)
	r.fail = "drop-site"
	tomlBefore := readBytes(t, b.Project.Config)
	stateBefore := readBytes(t, filepath.Join(b.Dir, ".weg", "state.json"))
	if _, err := DropSite(context.Background(), r, b, "two.localhost", false, siteOpts(t)); err == nil {
		t.Fatal("DropSite succeeded with a failing drop-site")
	}
	if g := readBytes(t, b.Project.Config); !bytes.Equal(g, tomlBefore) {
		t.Errorf("weg.toml changed:\n%s", g)
	}
	if g := readBytes(t, filepath.Join(b.Dir, ".weg", "state.json")); !bytes.Equal(g, stateBefore) {
		t.Errorf("state.json changed:\n%s", g)
	}
}

func TestDropSiteForgetsTheSiteAndKeepsComments(t *testing.T) {
	b, r := siteBench(t)
	if _, err := DropSite(context.Background(), r, b, "two.localhost", false, siteOpts(t)); err != nil {
		t.Fatal(err)
	}
	if g := string(readBytes(t, b.Project.Config)); g != sitesTomlWithoutTwo {
		t.Errorf("weg.toml =\n%s\nwant\n%s", g, sitesTomlWithoutTwo)
	}
	st := loadState(t, b.Dir)
	if !slices.Equal(st.Sites, []string{"one.localhost"}) || st.SiteApps["two.localhost"] != nil ||
		!slices.Equal(st.SiteApps["one.localhost"], []string{"erpnext"}) {
		t.Errorf("state = %+v, want only one.localhost", st)
	}
	nb, err := Open(b.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range kept(nb, st) {
		if k.Name == "two.localhost" {
			t.Errorf("the dropped site is still kept: %+v", k)
		}
	}
}

func TestDropSiteSkipsTheBackupWhenTold(t *testing.T) {
	b, r := siteBench(t)
	backup, err := DropSite(context.Background(), r, b, "two.localhost", true, siteOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"bench frappe drop-site two.localhost --db-root-username=root --db-root-password=s3cret --no-backup --force",
	}
	if g := benchLines(r, b); !slices.Equal(g, want) {
		t.Errorf("bench calls = %q, want %q", g, want)
	}
	if backup != (state.Backup{}) {
		t.Errorf("backup = %+v, want none", backup)
	}
	if _, err := os.Stat(filepath.Join(b.Dir, BackupRoot)); !os.IsNotExist(err) {
		t.Errorf("%s exists: %v", BackupRoot, err)
	}
}

func TestDropSiteOutsideConfigForgetsItFromState(t *testing.T) {
	b, r := siteBench(t)
	writeJSON(t, b.siteConfigPath("old.localhost"), map[string]any{"db_name": "_old"})
	if err := state.Update(b.Project.Root, func(st *state.State) error {
		st.Sites = append(st.Sites, "old.localhost")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := DropSite(context.Background(), r, b, "old.localhost", true, siteOpts(t)); err != nil {
		t.Fatal(err)
	}
	if g := string(readBytes(t, b.Project.Config)); g != sitesToml {
		t.Errorf("weg.toml changed:\n%s", g)
	}
	if st := loadState(t, b.Dir); slices.Contains(st.Sites, "old.localhost") {
		t.Errorf("state still records old.localhost: %v", st.Sites)
	}
}

func TestRestorePutsSiteConfigBackBeforeTheRestore(t *testing.T) {
	b, r := siteBench(t)
	backup, err := BackupSite(context.Background(), r, b, "two.localhost", siteOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	saved := readBytes(t, filepath.Join(b.Dir, backup.SiteConfig))
	writeJSON(t, b.siteConfigPath("two.localhost"), map[string]any{"db_name": "_changed"})

	r2, configAtRestore := &siteRunner{Fake: r.Fake}, []byte(nil)
	r2.onBench = func(args []string) {
		if slices.Contains(args, "restore") {
			configAtRestore = readBytes(t, b.siteConfigPath("two.localhost"))
		}
	}
	if err = RestoreSite(context.Background(), r2, b, "two.localhost", backup, true, siteOpts(t)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(configAtRestore, saved) {
		t.Errorf("site_config.json at restore = %q, want the saved %q", configAtRestore, saved)
	}
	calls := benchLines(r2, b)
	want := "bench frappe --site two.localhost restore $B/" + backup.Database +
		" --db-root-username=root --db-root-password=s3cret" +
		" --with-public-files=$B/" + backup.PublicFiles + " --with-private-files=$B/" + backup.PrivateFiles
	if len(calls) == 0 || calls[len(calls)-1] != want {
		t.Errorf("bench calls = %q, want the last to be %q", calls, want)
	}
}

func TestRestoreWithoutConfigKeepsTheCurrentOne(t *testing.T) {
	b, r := siteBench(t)
	backup, err := BackupSite(context.Background(), r, b, "two.localhost", siteOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	writeJSON(t, b.siteConfigPath("two.localhost"), map[string]any{"db_name": "_changed"})
	current := readBytes(t, b.siteConfigPath("two.localhost"))
	if err = RestoreSite(context.Background(), r, b, "two.localhost", backup, false, siteOpts(t)); err != nil {
		t.Fatal(err)
	}
	if g := readBytes(t, b.siteConfigPath("two.localhost")); !bytes.Equal(g, current) {
		t.Errorf("site_config.json = %q, want it kept as %q", g, current)
	}
}

func TestUseSiteMovesDefault(t *testing.T) {
	b, _ := siteBench(t)
	if err := UseSite(b, "two.localhost"); err != nil {
		t.Fatal(err)
	}
	cfg, err := wegtoml.Load(b.Project.Config)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Sites[0].DefaultSite || !cfg.Sites[1].DefaultSite {
		t.Errorf("defaults = %v, %v; want only two.localhost", cfg.Sites[0].DefaultSite, cfg.Sites[1].DefaultSite)
	}
	if g := string(readBytes(t, b.Project.Config)); !strings.Contains(g, "# The second site.\n") ||
		!strings.Contains(g, "# dropped by the tests") {
		t.Errorf("comments lost:\n%s", g)
	}
	if err = UseSite(b, "three.localhost"); err == nil {
		t.Error("UseSite of a site weg.toml does not list succeeded")
	}
}

func TestUninstallAppBacksUpThenForgetsTheApp(t *testing.T) {
	b, r := siteBench(t)
	if _, err := UninstallApp(context.Background(), r, b, "two.localhost", "erpnext", false, siteOpts(t)); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"bench frappe --site two.localhost backup --with-files --backup-path=$B/" + backupDir,
		"bench frappe --site two.localhost uninstall-app erpnext --yes --no-backup",
	}
	if g := benchLines(r, b); !slices.Equal(g, want) {
		t.Errorf("bench calls = %q, want %q", g, want)
	}
	cfg, err := wegtoml.Load(b.Project.Config)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sites[1].Apps) != 0 || !slices.Equal(cfg.Sites[0].Apps, []string{"erpnext"}) {
		t.Errorf("site apps = %v, %v", cfg.Sites[0].Apps, cfg.Sites[1].Apps)
	}
	if st := loadState(t, b.Dir); st.SiteApps["two.localhost"] != nil {
		t.Errorf("state still records erpnext on two.localhost: %v", st.SiteApps)
	}
}

func TestFailedUninstallLeavesConfigAndState(t *testing.T) {
	b, r := siteBench(t)
	r.fail = "uninstall-app"
	tomlBefore := readBytes(t, b.Project.Config)
	stateBefore := readBytes(t, filepath.Join(b.Dir, ".weg", "state.json"))
	if _, err := UninstallApp(context.Background(), r, b, "two.localhost", "erpnext", true, siteOpts(t)); err == nil {
		t.Fatal("UninstallApp succeeded with a failing uninstall-app")
	}
	if !bytes.Equal(readBytes(t, b.Project.Config), tomlBefore) ||
		!bytes.Equal(readBytes(t, filepath.Join(b.Dir, ".weg", "state.json")), stateBefore) {
		t.Error("a failed uninstall changed weg.toml or state.json")
	}
}

func TestUninstallAppRemovesAnAppSyncKeptOutsideApps(t *testing.T) {
	b, r := siteBench(t)
	// hrms is excluded; insights is no longer listed in [apps] at all.
	writeFile(t, b.Project.Config, sitesToml+"\n[apps.hrms]\nurl = \"https://github.com/frappe/hrms\"\nexcluded = true\n")
	if err := state.Update(b.Project.Root, func(st *state.State) error {
		st.SiteApps["one.localhost"] = append(st.SiteApps["one.localhost"], "insights", "hrms")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"insights", "hrms"} {
		if _, err := UninstallApp(context.Background(), r, b, "one.localhost", app, true, siteOpts(t)); err != nil {
			t.Fatalf("uninstall %s: %v", app, err)
		}
	}
	if st := loadState(t, b.Dir); !slices.Equal(st.SiteApps["one.localhost"], []string{"erpnext"}) {
		t.Errorf("state site apps = %v, want only erpnext", st.SiteApps["one.localhost"])
	}
	if _, err := UninstallApp(context.Background(), r, b, "two.localhost", "insights", true, siteOpts(t)); err == nil {
		t.Error("UninstallApp of an app neither weg.toml nor the state knows on the site succeeded")
	}
}

func TestInstallAppListsTheAppForTheSite(t *testing.T) {
	b, r := siteBench(t)
	if _, err := UninstallApp(context.Background(), r, b, "two.localhost", "erpnext", true, siteOpts(t)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b.appDir("erpnext"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := InstallApp(context.Background(), r, b, "two.localhost", "erpnext", siteOpts(t)); err != nil {
		t.Fatal(err)
	}
	if g := string(readBytes(t, b.Project.Config)); g != sitesToml {
		t.Errorf("weg.toml =\n%s\nwant it back to\n%s", g, sitesToml)
	}
	if st := loadState(t, b.Dir); !slices.Equal(st.SiteApps["two.localhost"], []string{"erpnext"}) {
		t.Errorf("state site apps = %v", st.SiteApps)
	}
	if err := InstallApp(context.Background(), r, b, "two.localhost", "frappe", siteOpts(t)); err == nil {
		t.Error("InstallApp of frappe succeeded")
	}
}

func TestListSitesNamesConfigStateAndDiskSites(t *testing.T) {
	b, _ := siteBench(t)
	writeJSON(t, b.siteConfigPath("disk.localhost"), map[string]any{"db_name": "_disk"})
	st := loadState(t, b.Dir)
	st.Sites = append(st.Sites, "kept.localhost")
	st.SiteApps["one.localhost"] = append(st.SiteApps["one.localhost"], "hrms")
	got := ListSites(b, st)
	want := []SiteInfo{
		{
			Name: "one.localhost", Default: true, InConfig: true, InState: true, Exists: true,
			Apps: []string{"erpnext", "hrms"},
		},
		{Name: "two.localhost", InConfig: true, InState: true, Exists: true, Apps: []string{"erpnext"}},
		{Name: "kept.localhost", InState: true, Apps: []string{}},
		{Name: "disk.localhost", Exists: true, Apps: []string{}},
	}
	if g, w := mustJSON(t, got), mustJSON(t, want); g != w {
		t.Errorf("sites =\n%s\nwant\n%s", g, w)
	}
}

func TestDropSiteRefusesBeforeDroppingWhenWegTomlCannotLoseTheSite(t *testing.T) {
	b, r := siteBench(t)
	// The editor cannot remove one element of an inline array of sites.
	const inline = `sites = [{name = "one.localhost", default = true}, {name = "two.localhost"}]

[frappe]
version = "15"
database = "mariadb"

[apps.erpnext]
url = "https://github.com/frappe/erpnext"
branch = "version-15"
`
	writeFile(t, b.Project.Config, inline)
	_, err := DropSite(context.Background(), r, b, "two.localhost", false, siteOpts(t))
	if err == nil || !strings.Contains(err.Error(), "two.localhost is written as an inline table") {
		t.Fatalf("DropSite = %v, want the inline table refusal", err)
	}
	if len(r.Calls()) != 0 {
		t.Errorf("ran %q before refusing", lines(r.Fake, b.Dir))
	}
	if g := string(readBytes(t, b.Project.Config)); g != inline {
		t.Errorf("weg.toml changed:\n%s", g)
	}
}

// gitAndFake runs git for real, with the host configuration shut out, and
// answers everything else from its Fake.
type gitAndFake struct {
	*run.Fake
	git *isolatedGit
}

func (g *gitAndFake) Run(ctx context.Context, c run.Cmd) error {
	if c.Name == "git" {
		return g.git.Run(ctx, c)
	}
	return g.Fake.Run(ctx, c)
}

func (g *gitAndFake) Output(ctx context.Context, c run.Cmd) ([]byte, error) {
	if c.Name == "git" {
		return g.git.Output(ctx, c)
	}
	return g.Fake.Output(ctx, c)
}

func TestCreateSiteAddsItAndAppliesOnlyItsSteps(t *testing.T) {
	b, tmp := newBench(t, benchToml)
	st := satisfy(t, b, tmp)
	if err := state.Update(b.Project.Root, func(s *state.State) error { *s = *st; return nil }); err != nil {
		t.Fatal(err)
	}
	// A change outside the new site that sync would act on.
	writeFile(t, b.appsTxtPath(), "frappe\n")
	f := &run.Fake{}
	f.Register(`process-compose version -U -u \S+$`, fakeVersion, 0)
	f.Register(`process-compose up -t=false -U -u \S+ -f \S+ --ordered-shutdown mariadb redis$`, "", 0)
	f.Register(`process-compose process list -o json -U -u \S+$`, fakeDBList, 0)
	f.Register(`/mariadb-admin --no-defaults -S \S+ (ping|-u root status)$`, "", 0)
	f.Register(`^devbox run -c `, "", 0)
	r := &gitAndFake{Fake: f, git: &isolatedGit{Runner: run.Exec{}}}

	site := wegtoml.SiteConfig{Name: "three.localhost", Apps: []string{"erpnext"}}
	plan, err := CreateSite(context.Background(), r, b, site, siteOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"start-db", "new-site:three.localhost", "install-apps:three.localhost"}
	if g := kinds(plan); !slices.Equal(g, want) {
		t.Errorf("steps = %q, want %q", g, want)
	}
	if g := string(readBytes(t, b.appsTxtPath())); g != "frappe\n" {
		t.Errorf("apps.txt was rewritten: %q", g)
	}
	cfg, err := wegtoml.Load(b.Project.Config)
	if err != nil {
		t.Fatal(err)
	}
	if last := cfg.Sites[len(cfg.Sites)-1]; last.Name != "three.localhost" || !slices.Equal(last.Apps, site.Apps) {
		t.Errorf("last [[sites]] = %+v, want three.localhost", last)
	}
	if got := loadState(t, b.Dir); !slices.Contains(got.Sites, "three.localhost") ||
		!slices.Equal(got.SiteApps["three.localhost"], []string{"erpnext"}) {
		t.Errorf("state = %+v, want three.localhost with erpnext", got)
	}
}
