package compat

import (
	"reflect"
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
			if v.Field(i).IsZero() {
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
	if p16.Branch != "version-16" || p16.Python != "3.14" || p16.PackageManager != "pnpm" {
		t.Errorf("unexpected v16 profile: %+v", p16)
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
