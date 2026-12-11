package site

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/fsutil"
)

var update = flag.Bool("update", false, "rewrite golden files")

// goldenSiteConfig sets every field of a site config, with times in a zone
// other than UTC so the offset is part of the written bytes.
func goldenSiteConfig() *SiteConfig {
	zone := time.FixedZone("IST", 5*3600+30*60)
	c := NewSiteConfig("https://erp.example.com", "erp")
	c.Site.ClonedAt = time.Date(2026, 3, 14, 9, 26, 53, 0, zone)
	c.Site.Auth.Method = "password"
	c.Site.Frappe.Version = "15.48.1"
	c.Site.Apps["frappe"] = AppInfo{Version: "15.48.1"}
	c.Site.Apps["erpnext"] = AppInfo{Version: "15.40.0"}
	c.Scope.Modules = []string{"Custom", "Selling"}
	c.Modules["Selling"] = ModuleInfo{App: "erpnext"}
	c.Modules["Stock"] = ModuleInfo{App: "erpnext"}
	c.Sync.LastSync = time.Date(2026, 3, 15, 18, 4, 5, 0, zone)
	c.Sync.Entities.ClientScript = false
	c.Sync.Entities.Workspace = true
	c.Sync.Entities.Dashboard = true
	c.Sync.Exclude.Patterns = []string{"*.pyc", "custom/selling/doctype/tmp_*"}
	c.Versions["custom/selling/doctype/quotation/quotation.json"] = VersionInfo{
		Version:  "2026-03-15 18:03:59.123456",
		Modified: time.Date(2026, 3, 15, 18, 3, 59, 123456000, zone),
	}
	c.Versions["custom/stock/report/stock_ledger/stock_ledger.json"] = VersionInfo{
		Version:  "2026-03-01 07:00:00",
		Modified: time.Date(2026, 3, 1, 7, 0, 0, 0, zone),
	}
	return c
}

// TestSiteConfigGolden pins the bytes Save writes. site.toml is committed in
// every export, so a change here changes the replay's reconcile commit.
func TestSiteConfigGolden(t *testing.T) {
	dir := t.TempDir()
	if err := goldenSiteConfig().Save(dir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, ".weg", "site.toml"))
	if err != nil {
		t.Fatal(err)
	}
	const golden = "testdata/site.toml.golden"
	if *update {
		if werr := fsutil.AtomicWrite(golden, got, 0o644); werr != nil {
			t.Fatal(werr)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("Save wrote\n%s\nwant (%s, run with -update)\n%s", got, golden, want)
	}
}
