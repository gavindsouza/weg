package compat

import (
	"flag"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

func TestLookupSupported(t *testing.T) {
	for _, major := range []int{15, 16} {
		p, err := Lookup(major)
		if err != nil {
			t.Fatalf("Lookup(%d): %v", major, err)
		}
		if p.Major != major {
			t.Errorf("Lookup(%d).Major = %d", major, p.Major)
		}
		v := reflect.ValueOf(p)
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if f.Name != "Develop" && v.Field(i).IsZero() {
				t.Errorf("Lookup(%d).%s is empty", major, f.Name)
			}
		}
	}
}

func TestLookupValues(t *testing.T) {
	p15, _ := Lookup(15)
	p16, _ := Lookup(16)
	if p15.Branch != "version-15" || p15.Node != "20" || p15.PackageManager != "yarn" {
		t.Errorf("unexpected v15 profile: %+v", p15)
	}
	if p16.Branch != "version-16" || p16.Python != "3.14" || p16.PackageManager != "yarn" {
		t.Errorf("unexpected v16 profile: %+v", p16)
	}
}

func TestMariaDBSupported(t *testing.T) {
	if got := MariaDBSupported(16); got != ">=10.6,<11.9" {
		t.Errorf("MariaDBSupported(16) = %q", got)
	}
	if got := MariaDBSupported(15); got != "" {
		t.Errorf("MariaDBSupported(15) = %q, want none recorded", got)
	}
}

func TestLookupUnsupported(t *testing.T) {
	for _, major := range []int{14, 17, 0} {
		_, err := Lookup(major)
		if got := errs.ExitCode(err); got != errs.ExitUsage {
			t.Errorf("Lookup(%d) exit code = %d, want %d", major, got, errs.ExitUsage)
		}
		if got := errs.ToPayload(err).Code; got != errs.CodeUnsupportedVersion {
			t.Errorf("Lookup(%d) code = %q", major, got)
		}
	}
}

func TestSupported(t *testing.T) {
	if got := Supported(); !reflect.DeepEqual(got, []int{15, 16}) {
		t.Errorf("Supported() = %v, want [15 16]", got)
	}
}

func TestParseMajor(t *testing.T) {
	tests := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"15", 15, false},
		{"v15", 15, false},
		{"version-15", 15, false},
		{"15.3.1", 15, false},
		{"v16.2.0", 16, false},
		{"", 0, true},
		{"v", 0, true},
		{"abc", 0, true},
		{"15.", 0, true},
		{"v15-beta", 0, true},
		{"version-", 0, true},
		{"-15", 0, true},
	}
	for _, tt := range tests {
		got, err := ParseMajor(tt.in)
		if (err != nil) != tt.wantErr {
			t.Errorf("ParseMajor(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			continue
		}
		if err != nil && errs.ExitCode(err) != errs.ExitUsage {
			t.Errorf("ParseMajor(%q) exit code = %d", tt.in, errs.ExitCode(err))
		}
		if got != tt.want {
			t.Errorf("ParseMajor(%q) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestIsVersionBranch(t *testing.T) {
	for in, want := range map[string]bool{
		"version-15":    true,
		"version-16":    true,
		"version-14":    true,
		"develop":       false,
		"main":          false,
		"version-":      false,
		"version-15-x":  false,
		"v15":           false,
		"15":            false,
		"my-version-15": false,
	} {
		if got := IsVersionBranch(in); got != want {
			t.Errorf("IsVersionBranch(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestDecodeRejectsBadData(t *testing.T) {
	if _, err := decode("[frappe.15\nbranch ="); err == nil {
		t.Error("decode accepted malformed TOML")
	}
	if _, err := decode("[frappe.x]\nbranch = \"b\"\n"); err == nil {
		t.Error("decode accepted a non-numeric major")
	}
}

func TestMustDecodePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("mustDecode did not panic on invalid data")
		}
	}()
	mustDecode("not toml [")
}

func TestDecodeRejectsUnknownKey(t *testing.T) {
	if _, err := decode("[frappe.15]\nbranch = \"b\"\npyhton = \"3\"\n"); err == nil {
		t.Error("decode accepted an unknown key")
	}
}

var update = flag.Bool("update", false, "rewrite golden files")

func TestResolve(t *testing.T) {
	tests := []struct {
		in         string
		wantMajor  int
		wantBranch string
		develop    bool
		wantErr    bool
	}{
		{"15", 15, "version-15", false, false},
		{"v16", 16, "version-16", false, false},
		{"version-16", 16, "version-16", false, false},
		{"16.2.0", 16, "version-16", false, false},
		{"develop", 16, "develop", true, false},
		{"v14", 0, "", false, true},
		{"nightly", 0, "", false, true},
		{"", 0, "", false, true},
	}
	for _, tt := range tests {
		p, err := Resolve(tt.in)
		if (err != nil) != tt.wantErr {
			t.Errorf("Resolve(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			continue
		}
		if err != nil {
			if got := errs.ToPayload(err).Code; got != errs.CodeUnsupportedVersion {
				t.Errorf("Resolve(%q) code = %q", tt.in, got)
			}
			continue
		}
		if p.Major != tt.wantMajor || p.Branch != tt.wantBranch || p.Develop != tt.develop {
			t.Errorf("Resolve(%q) = %+v", tt.in, p)
		}
	}
}

func TestDevboxPackagesGolden(t *testing.T) {
	var b strings.Builder
	for _, m := range Supported() {
		p, err := Lookup(m)
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString("[" + p.Branch + "]\n")
		for _, spec := range DevboxPackages(p) {
			b.WriteString(spec + "\n")
		}
	}
	const path = "testdata/devbox-packages.golden"
	if *update {
		if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != b.String() {
		t.Errorf("devbox packages differ from %s (run with -update):\n%s", path, b.String())
	}
}

// Flow's minimum is the first v16 tag with the Flow doctypes (ADR 0013); an
// unknown feature is an error, never an empty minimum.
func TestFeatureMinimum(t *testing.T) {
	if got, err := FeatureMinimum("flow"); err != nil || got != "16.60.0" {
		t.Errorf(`FeatureMinimum("flow") = %q, %v; want "16.60.0"`, got, err)
	}
	if got, err := FeatureMinimum("nope"); err == nil || got != "" {
		t.Errorf(`FeatureMinimum("nope") = %q, %v; want an error`, got, err)
	}
}

// ADR 0016 tested process-compose 1.124.0; the pin is a version, never empty.
func TestProcessComposePin(t *testing.T) {
	if got := ProcessComposePin(); got != "1.124.0" {
		t.Errorf("ProcessComposePin() = %q, want 1.124.0", got)
	}
}

// Node 20 builds after 20.20.1 are marked end of life in nixpkgs and are not
// in the binary cache, so nodejs@20 compiles Node from source. The v15
// bench pins the last cached release while the profile still says Node 20.
func TestDevboxNodeSpec(t *testing.T) {
	for major, want := range map[int]string{15: "nodejs@20.20.1", 16: "nodejs@24"} {
		p, err := Lookup(major)
		if err != nil {
			t.Fatal(err)
		}
		if got := DevboxPackages(p)[1]; got != want {
			t.Errorf("DevboxPackages(v%d) node = %q, want %q", major, got, want)
		}
	}
	if p, _ := Lookup(15); p.Node != "20" {
		t.Errorf("v15 Node = %q, want the major 20", p.Node)
	}
}

// Frappe 16's mysqlclient builds against MariaDB Connector/C, so its
// bench gets pkg-config and the connector's dev output; Frappe 15 builds
// nothing.
func TestPythonBuildPackages(t *testing.T) {
	p15, _ := Lookup(15)
	if got := PythonBuildPackages(p15); len(got) != 0 {
		t.Errorf("PythonBuildPackages(v15) = %+v, want none", got)
	}
	p16, _ := Lookup(16)
	want := []BuildPackage{
		{Name: "pkg-config", Version: "latest"},
		{Name: "libmysqlclient", Version: "latest", Outputs: []string{"out", "dev"}},
	}
	if got := PythonBuildPackages(p16); !reflect.DeepEqual(got, want) {
		t.Errorf("PythonBuildPackages(v16) = %+v, want %+v", got, want)
	}
}
