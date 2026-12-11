/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package export

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/site"
)

func TestPathSegment(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Sales Invoice", "sales_invoice"},
		{"my-script", "my_script"},
		{"Sales/Purchase", "sales_purchase"},
		{`a\b`, "a_b"},
		{"..", "__"},
		{"../../etc/passwd", "___.._etc_passwd"},
		{".git", "_git"},
		{".hidden.name", "_hidden.name"},
		{"v1.2", "v1.2"},
		{"", "_"},
	}
	for _, tt := range tests {
		if got := Segment(tt.in); got != tt.want {
			t.Errorf("Segment(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// The site branch takes its last segment from the site's name as an
// export path segment does.
func TestSiteBranch(t *testing.T) {
	for in, want := range map[string]string{
		"catalog": "weg/site/catalog", "My Site": "weg/site/my_site", ".git": "weg/site/_git", "": "weg/site/_",
	} {
		if got := SiteBranch(in); got != want {
			t.Errorf("SiteBranch(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckExportPath(t *testing.T) {
	ok := []string{"projects/server_script/calc.json", "_/doctype/x/x.json", "modules.txt"}
	bad := []string{
		"", "../x.json", "a/../../x.json", "a/../b.json", "/etc/x.json", "./a.json",
		".git/hooks/x.json", ".weg/site.toml", "a//b.json",
	}
	for _, p := range ok {
		if err := CheckExportPath(p); err != nil {
			t.Errorf("CheckExportPath(%q) = %v, want nil", p, err)
		}
	}
	for _, p := range bad {
		if err := CheckExportPath(p); err == nil {
			t.Errorf("CheckExportPath(%q) accepted", p)
		}
	}
}

func TestWriteEntityRefusesEscapingPath(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "catalog")
	err := WriteEntity(base, site.Entity{Name: "../victim", FilePath: "../victim.json", Data: map[string]any{"a": 1}})
	if err == nil || !strings.Contains(err.Error(), "refusing export path") {
		t.Fatalf("WriteEntity error = %v, want a refusal", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Errorf("wrote %v", entries)
	}
}

func TestCheckEntityPaths(t *testing.T) {
	entities := []site.Entity{
		{Type: site.EntityServerScript, Name: "Calc", FilePath: "projects/server_script/calc.json"},
		{Type: site.EntityServerScript, Name: "../victim", FilePath: "../victim.json"},
	}
	err := CheckEntityPaths(entities)
	if err == nil || !strings.Contains(err.Error(), `"../victim"`) || strings.Contains(err.Error(), "Calc") {
		t.Errorf("CheckEntityPaths = %v, want only ../victim named", err)
	}
	if err := CheckEntityPaths(entities[:1]); err != nil {
		t.Errorf("CheckEntityPaths(safe) = %v", err)
	}
}
