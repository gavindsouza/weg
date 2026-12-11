package env

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
)

func testFactory() *cmdutil.Factory {
	ios, _, _, _ := iostreams.Test()
	return &cmdutil.Factory{IOStreams: ios}
}

func TestSyncFlags(t *testing.T) {
	var got *SyncOptions
	cmd := NewCmdSync(testFactory(), func(o *SyncOptions) error { got = o; return nil })
	cmd.SetArgs([]string{"--dry-run", "--update", "--json", "--allow-version-change"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !got.DryRun || !got.Update || !got.Output.JSON || !got.AllowVersionChange {
		t.Errorf("options %+v: want dry-run, update, json and allow-version-change set", got)
	}
}

func TestSyncRejectsArguments(t *testing.T) {
	cmd := NewCmdSync(testFactory(), func(*SyncOptions) error { return nil })
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs([]string{"x"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("sync accepted an argument")
	}
}

func TestSyncOutsideAProjectIsANoProjectUsageError(t *testing.T) {
	t.Chdir(t.TempDir())
	cmd := NewCmdSync(testFactory(), nil)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err := cmd.Execute()
	if code := errs.ExitCode(err); code != errs.ExitUsage {
		t.Fatalf("exit code %d (%v), want %d", code, err, errs.ExitUsage)
	}
}

func TestSyncResultRendersAnEmptyPlanAsNothing(t *testing.T) {
	var buf bytes.Buffer
	if err := (SyncResult{Plan: env.Plan{}}).RenderText(&buf, false); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(buf.String()) != "" {
		t.Errorf("an empty plan printed %q", buf.String())
	}
}

// goingBackBench writes a bench whose weg.toml asks for Frappe 15 again
// after a completed change to 16 that backed up one of its two sites, and
// changes into it. It returns the state file's content.
func goingBackBench(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"weg.toml": `[frappe]
version = "15"

[apps.frappe]
url = "https://github.com/frappe/frappe"

[[sites]]
name = "a.localhost"
default = true
`,
		".weg/state.json": `{
  "version": 1,
  "frappe": "16",
  "version_change": {
    "from": "15",
    "to": "16",
    "backups": {"a.localhost": {"dir": ".weg/backups/a.localhost/20260101T000000Z", "database": "a.sql.gz"}},
    "apps": {"frappe": {"branch": "version-15", "commit": "c0ffee"}},
    "completed": true
  }
}
`,
		"sites/a.localhost/site_config.json": `{"db_name": "_a"}`,
		"sites/b.localhost/site_config.json": `{"db_name": "_b"}`,
	}
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	return files[".weg/state.json"]
}

func TestSyncGoingBackIsRefusedWithoutTheFlagOrABackup(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
		code string
		want string
	}{
		{"no flag", nil, errs.CodeNeedsConfirmation, "rerun with --allow-version-change"},
		{"a site without a backup", []string{"--allow-version-change"}, errs.CodeNoBackup, "took no backup of b.localhost"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := goingBackBench(t)
			ios, _, out, _ := iostreams.Test()
			f := &run.Fake{}
			cmd := NewCmdSync(&cmdutil.Factory{IOStreams: ios, Runner: f}, nil)
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			cmd.SetArgs(tt.args)
			err := cmd.Execute()
			var e *errs.Error
			if !errors.As(err, &e) || e.Exit != errs.ExitRefused || e.Code != tt.code || !strings.Contains(e.Message, tt.want) {
				t.Fatalf("sync = %v, want a %s refusal saying %q", err, tt.code, tt.want)
			}
			if !strings.Contains(out.String(), "Frappe version change 16 -> 15 (going back):") {
				t.Errorf("stdout:\n%s", out.String())
			}
			if after, rerr := os.ReadFile(filepath.Join(".weg", "state.json")); rerr != nil || string(after) != before {
				t.Errorf("the state changed: %s", after)
			}
			if calls := f.Calls(); len(calls) != 0 {
				t.Errorf("a refused sync ran %d tools", len(calls))
			}
		})
	}
}
