package tests

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	clisite "github.com/gavindsouza/weg/internal/cli/site"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/gavindsouza/weg/internal/testutil"
)

// captureJSON redirects output to a buffer with JSON format and restores on cleanup.
func captureJSON(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := output.CaptureForTest(t)
	output.CurrentFormat = output.FormatJSON
	return buf
}

// runWeg executes `weg <args...>` through the fully-wired root command,
// discarding cobra's own output (help/usage text).
func runWeg(t *testing.T, args ...string) error {
	t.Helper()
	root := rootCommand(t)
	root.SetArgs(args)
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	return root.Execute()
}

// --- Site list behavioral tests ---

// runSiteList runs `weg site list --json` in dir on the site group built
// from a Factory with buffer streams: rebuilt commands write to the
// Factory's streams, which the root fixes once per process, and do not
// read the global -o (ADR 0024), so --json asks for the JSON.
func runSiteList(t *testing.T, dir string) (string, error) {
	t.Helper()
	oldWd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)

	ios, _, out, _ := iostreams.Test()
	f := &cmdutil.Factory{IOStreams: ios, Getenv: func(string) string { return "" }}
	c := clisite.NewCmdSite(f)
	c.SetArgs([]string{"list", "--json"})
	c.SetOut(&bytes.Buffer{})
	c.SetErr(&bytes.Buffer{})
	err := c.Execute()
	return out.String(), err
}

func TestSiteList_EmptyBench(t *testing.T) {
	bench := testutil.NewBench(t).Build()

	out, err := runSiteList(t, bench)
	if err != nil {
		t.Fatalf("site list failed: %v", err)
	}

	// Empty bench with no sites configured in weg.toml and no site dirs
	var sites []map[string]any
	if err := json.Unmarshal([]byte(out), &sites); err != nil {
		t.Fatalf("invalid JSON output: %v\noutput: %s", err, out)
	}
	if len(sites) != 0 {
		t.Errorf("expected 0 sites, got %d", len(sites))
	}
}

func TestSiteList_WithSites(t *testing.T) {
	bench := testutil.NewBench(t).
		WithApp("frappe").
		WithSite("test.localhost").
		WithSite("prod.localhost").
		Build()

	out, err := runSiteList(t, bench)
	if err != nil {
		t.Fatalf("site list failed: %v", err)
	}
	if out == "" {
		t.Fatal("expected output for bench with sites")
	}

	var sites []map[string]any
	if err := json.Unmarshal([]byte(out), &sites); err != nil {
		t.Fatalf("invalid JSON output: %v\noutput: %s", err, out)
	}

	if len(sites) < 2 {
		t.Errorf("expected at least 2 sites, got %d", len(sites))
	}

	// Verify site names are present
	names := make(map[string]bool)
	for _, s := range sites {
		if name, ok := s["name"].(string); ok {
			names[name] = true
		}
	}
	for _, expected := range []string{"test.localhost", "prod.localhost"} {
		if !names[expected] {
			t.Errorf("site %q not found in output", expected)
		}
	}
}

// --- App list behavioral tests ---

func TestAppList_BenchWithApps(t *testing.T) {
	bench := testutil.NewBench(t).
		WithWegToml(`[frappe]
version = "15"

[apps.frappe]
url = "https://github.com/frappe/frappe"
branch = "version-15"

[apps.erpnext]
url = "https://github.com/frappe/erpnext"
branch = "version-15"
`).
		WithApp("frappe").
		WithApp("erpnext").
		Build()

	buf := captureJSON(t)

	oldWd, _ := os.Getwd()
	os.Chdir(bench)
	defer os.Chdir(oldWd)

	if err := runWeg(t, "-o", "json", "app", "list"); err != nil {
		t.Fatalf("app list failed: %v", err)
	}

	out := buf.String()
	if out == "" {
		t.Fatal("expected output for bench with apps")
	}

	var apps []map[string]any
	if err := json.Unmarshal([]byte(out), &apps); err != nil {
		t.Fatalf("invalid JSON output: %v\noutput: %s", err, out)
	}

	if len(apps) < 2 {
		t.Errorf("expected at least 2 apps, got %d", len(apps))
	}

	// Verify app fields
	names := make(map[string]bool)
	for _, a := range apps {
		if name, ok := a["name"].(string); ok {
			names[name] = true
		}
		// Every app should have a status field
		if _, ok := a["status"]; !ok {
			t.Error("app missing status field")
		}
	}
	for _, expected := range []string{"frappe", "erpnext"} {
		if !names[expected] {
			t.Errorf("app %q not found in output", expected)
		}
	}
}

func TestAppList_NotWegProject(t *testing.T) {
	tmpDir := t.TempDir() // empty dir, not a weg project

	oldWd, _ := os.Getwd()
	os.Chdir(tmpDir)
	defer os.Chdir(oldWd)

	output.SaveForTest(t) // PersistentPreRunE mutates output globals

	if err := runWeg(t, "app", "list"); err == nil {
		t.Error("expected error for non-weg project")
	}
}
