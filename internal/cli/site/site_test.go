package site

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

const benchToml = `[frappe]
version = "15"

[apps.frappe]
url = "https://github.com/frappe/frappe"
branch = "version-15"

[[sites]]
name = "a.localhost"
default = true
apps = ["frappe"]

[[sites]]
name = "b.localhost"
apps = ["frappe"]
`

// newBench makes a bench with two sites, changes into it and returns its
// physical path, the form the project root takes: on macOS t.TempDir sits
// under a symlink (/tmp is /private/tmp).
func newBench(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"weg.toml":                           benchToml,
		"apps/frappe/frappe/__init__.py":     "",
		"sites/a.localhost/site_config.json": "{}",
		"sites/b.localhost/site_config.json": "{}",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	return dir
}

func testFactory() (*cmdutil.Factory, *bytes.Buffer, *bytes.Buffer) {
	ios, _, out, errOut := iostreams.Test()
	return &cmdutil.Factory{
		IOStreams: ios,
		Runner:    &run.Fake{},
		Getenv:    func(string) string { return "" },
	}, out, errOut
}

func execute(t *testing.T, cmd *cobra.Command, args ...string) error {
	t.Helper()
	cmd.SetArgs(args)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SilenceUsage = true
	return cmd.ExecuteContext(t.Context())
}

func TestListJSON(t *testing.T) {
	newBench(t)
	f, out, _ := testFactory()
	if err := execute(t, NewCmdList(f, nil), "--json"); err != nil {
		t.Fatal(err)
	}
	var got []env.SiteInfo
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("stdout %q: %v", out, err)
	}
	if len(got) != 2 || got[0].Name != "a.localhost" || !got[0].Default || got[1].Default {
		t.Errorf("sites = %+v", got)
	}
}

func TestListText(t *testing.T) {
	newBench(t)
	f, out, _ := testFactory()
	if err := execute(t, NewCmdList(f, nil)); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "SITE ") || !strings.Contains(out.String(), "a.localhost  yes") {
		t.Errorf("table:\n%s", out)
	}
	for line := range strings.Lines(out.String()) {
		if strings.TrimRight(line, "\n") != strings.TrimSpace(strings.TrimRight(line, "\n")) {
			t.Errorf("line %q has trailing space", line)
		}
	}
}

func TestListEmptyIsAnEmptyArray(t *testing.T) {
	dir := newBench(t)
	if err := os.WriteFile(filepath.Join(dir, "weg.toml"), []byte("[frappe]\nversion = \"15\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "sites")); err != nil {
		t.Fatal(err)
	}
	f, out, _ := testFactory()
	if err := execute(t, NewCmdList(f, nil), "--json"); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != "[]" {
		t.Errorf("stdout = %q", out)
	}
}

func TestDestructiveCommandsRefuseOffATerminal(t *testing.T) {
	dir := newBench(t)
	before, err := os.ReadFile(filepath.Join(dir, "weg.toml"))
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(dir, "backup")
	if err = os.MkdirAll(backup, 0o755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(backup, "20260101_000000-b_localhost-database.sql.gz"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args []string
		flag string
	}{
		{[]string{"drop", "b.localhost"}, "--destroy"},
		{[]string{"uninstall-app", "b.localhost", "erpnext"}, "--destroy"},
		{[]string{"restore", "b.localhost", "--from", backup}, "--overwrite"},
	} {
		f, out, errOut := testFactory()
		err := execute(t, NewCmdSite(f), tt.args...)
		if got := errs.ExitCode(err); got != 3 {
			t.Errorf("%v: exit %d (%v), want 3", tt.args, got, err)
		}
		if err != nil && !strings.Contains(err.Error(), tt.flag) {
			t.Errorf("%v: error %q does not name %s", tt.args, err, tt.flag)
		}
		if out.Len() != 0 || errOut.Len() != 0 {
			t.Errorf("%v: stdout %q stderr %q", tt.args, out, errOut)
		}
	}
	after, _ := os.ReadFile(filepath.Join(dir, "weg.toml"))
	if !bytes.Equal(before, after) {
		t.Errorf("weg.toml changed:\n%s", after)
	}
}

func TestBrowsePrintsTheAddress(t *testing.T) {
	newBench(t)
	f, out, errOut := testFactory()
	if err := execute(t, NewCmdBrowse(f, nil), "b.localhost"); err != nil {
		t.Fatal(err)
	}
	if out.String() != "http://b.localhost:8000\n" || errOut.Len() != 0 {
		t.Errorf("stdout %q stderr %q", out, errOut)
	}
}

func TestRestoreDefaultsToTheNewestBackup(t *testing.T) {
	dir := newBench(t)
	for _, stamp := range []string{"20260101T000000Z", "20260301T000000Z", "20260201T000000Z"} {
		if err := os.MkdirAll(filepath.Join(dir, env.BackupRoot, "a.localhost", stamp), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b, err := env.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	got, err := (&RestoreOptions{Site: "a.localhost"}).backupDir(b)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, env.BackupRoot, "a.localhost", "20260301T000000Z"); got != want {
		t.Errorf("backupDir = %s, want %s", got, want)
	}
	if _, err = (&RestoreOptions{Site: "b.localhost"}).backupDir(b); errs.ExitCode(err) != 2 {
		t.Errorf("no backups: %v", err)
	}
}

func TestFlags(t *testing.T) {
	f, _, _ := testFactory()
	var drop *DropOptions
	if err := execute(t, NewCmdDrop(f, func(o *DropOptions) error { drop = o; return nil }),
		"x.localhost", "--destroy", "--no-backup"); err != nil {
		t.Fatal(err)
	}
	if drop.Site != "x.localhost" || !drop.Destroy || !drop.NoBackup {
		t.Errorf("drop = %+v", drop)
	}
	var nw *NewOptions
	if err := execute(t, NewCmdNew(f, func(o *NewOptions) error { nw = o; return nil }),
		"x.localhost", "--apps", "erpnext,hrms", "--default"); err != nil {
		t.Fatal(err)
	}
	if nw.Name != "x.localhost" || len(nw.Apps) != 2 || !nw.Default {
		t.Errorf("new = %+v", nw)
	}
	if err := execute(t, NewCmdInstallApp(f, nil), "only-site"); errs.ExitCode(err) != 2 {
		t.Errorf("install-app without an app: %v", err)
	}
}

func TestRestoreFromVersionChangeNeedsARecordedBackup(t *testing.T) {
	newBench(t)
	f, _, _ := testFactory()
	var opts *RestoreOptions
	if err := execute(t, NewCmdRestore(f, func(o *RestoreOptions) error { opts = o; return nil }),
		"a.localhost", "--from-version-change", "--overwrite"); err != nil {
		t.Fatal(err)
	}
	if !opts.FromVersionChange || !opts.Overwrite {
		t.Errorf("restore = %+v", opts)
	}
	// No change is recorded: a usage error, and nothing runs.
	err := execute(t, NewCmdRestore(f, nil), "a.localhost", "--from-version-change", "--overwrite")
	if errs.ExitCode(err) != errs.ExitUsage || !strings.Contains(err.Error(), "no Frappe version change is recorded") {
		t.Errorf("restore without a recorded change = %v", err)
	}
	err = execute(t, NewCmdRestore(f, nil), "a.localhost", "--from-version-change", "--from", "x")
	if errs.ExitCode(err) != errs.ExitUsage {
		t.Errorf("--from with --from-version-change = %v", err)
	}
	fake, ok := f.Runner.(*run.Fake)
	if !ok {
		t.Fatalf("runner %T", f.Runner)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("ran %d tools", len(calls))
	}
}
