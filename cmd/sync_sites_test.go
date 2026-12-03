package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/config"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/gavindsouza/weg/internal/state"
)

func TestSyncKeepsSiteRemovedFromConfig(t *testing.T) {
	output.SaveForTest(t)
	output.Writer = &bytes.Buffer{}
	benchPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(benchPath, "sites"), 0o755); err != nil {
		t.Fatal(err)
	}
	st := state.NewState()
	st.AddSite(state.SiteState{Name: "old.localhost"})

	diff := &state.Diff{SitesToRemove: []string{"old.localhost"}}
	if err := handleBenchSites(benchPath, &config.BenchConfig{}, st, diff); err != nil {
		t.Fatal(err)
	}
	if !st.HasSite("old.localhost") {
		t.Fatal("sync acted on a site missing from the config; it must never drop a database")
	}
}

func TestDisplayChangesNamesExplicitDropCommand(t *testing.T) {
	output.SaveForTest(t)
	var buf bytes.Buffer
	output.Writer = &buf
	output.Level = output.VerbosityNormal

	displayChanges(&state.Diff{SitesToRemove: []string{"old.localhost"}})

	out := buf.String()
	for _, want := range []string{"weg site drop old.localhost", "kept"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}
