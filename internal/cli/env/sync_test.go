package env

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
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
