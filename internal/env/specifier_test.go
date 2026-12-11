package env

import "testing"

func TestSpecifierAdmits(t *testing.T) {
	tests := []struct {
		spec, version string
		want          bool
	}{
		// ADR 0014's evidence: Frappe's requires-python on each branch.
		{">=3.11,<3.15", "3.11", true},
		{">=3.11,<3.15", "3.14", true},
		{">=3.11,<3.15", "3.10", false},
		{">=3.11,<3.15", "3.15", false},
		{">=3.14,<3.15", "3.14", true},
		{">=3.14,<3.15", "3.11", false},
		{">=3.14,<3.15", "3.12", false},
		// ERPNext v16's requires-python.
		{">=3.14", "3.14", true},
		{">=3.14", "3.11", false},
		// Frappe's engines.node on each branch.
		{">=18", "20", true},
		{">=18", "24", true},
		{">=24", "24", true},
		{">=24", "20", false},
		// ERPNext's frappe-dependencies against Frappe's __version__.
		{">=15.111.0,<16.0.0", "15.129.0", true},
		{">=15.111.0,<16.0.0", "16.62.2", false},
		{">=15.111.0,<16.0.0", "15.100.0", false},
		{">=16.60.0,<17.0.0", "16.62.2", true},
		{">=16.60.0,<17.0.0", "15.129.0", false},
		{">=16.60.0,<17.0.0", "16.56.0", false},
		// The rest of the subset.
		{"==3.14", "3.14", true},
		{"==3.14", "3.14.0", true},
		{"==3.14", "3.12", false},
		{"==3.11.*", "3.11", true},
		{"==3.11.*", "3.12", false},
		{"!=3.12", "3.12", false},
		{"!=3.12", "3.14", true},
		{">3.14", "3.14", false},
		{"<=3.14", "3.14", true},
		{"~=3.11", "3.14", true},
		{"~=3.11", "4.0", false},
		{"~=3.11.0", "3.12", false},
		{"~=3.11.0", "3.11.4", true},
		{"^20", "20", true},
		{"^20", "24", false},
		{"^18", "20", false},
		{"^0.2.3", "0.2.9", true},
		{"^0.2.3", "0.3.0", false},
		{"~20.1", "20.1.5", true},
		{"~20.1", "20.2", false},
		{"~20", "20.9", true},
		{"~20", "21", false},
		{">=18 <22", "20", true},
		{">=18 <22", "24", false},
		{">= 18", "20", true},
		{"18 || 20", "20", true},
		{"18 || 20", "22", false},
		{"20.x", "20.11.1", true},
		{"24", "24", true},
		{"24", "22", false},
		{"v24", "24", true},
		{">=17.0.0", "17.0.0-dev", false},
		{"<17.0.0", "17.0.0-dev", true},
	}
	for _, tt := range tests {
		spec, err := parseSpecifier(tt.spec)
		if err != nil {
			t.Errorf("parseSpecifier(%q): %v", tt.spec, err)
			continue
		}
		v, ok := parseVersion(tt.version)
		if !ok {
			t.Errorf("parseVersion(%q) failed", tt.version)
			continue
		}
		if got := spec.admits(v); got != tt.want {
			t.Errorf("%q admits %s = %v, want %v", tt.spec, tt.version, got, tt.want)
		}
	}
}

func TestSpecifierRefusesWhatItCannotRead(t *testing.T) {
	for _, spec := range []string{"", "  ", ">=", "1.2 - 2.3", "~=3", ">=3.x.1", "latest"} {
		if _, err := parseSpecifier(spec); err == nil {
			t.Errorf("parseSpecifier(%q) accepted it", spec)
		}
	}
}

func TestParseVersion(t *testing.T) {
	for _, s := range []string{"15.129.0", "16.62.2", "3.14", "24", "17.0.0-dev", "16.0.0+abc"} {
		if _, ok := parseVersion(s); !ok {
			t.Errorf("parseVersion(%q) failed", s)
		}
	}
	for _, s := range []string{"", "16.x.x-develop", "1.2.3.4.5", "a.b", "01.2", "1..2"} {
		if _, ok := parseVersion(s); ok {
			t.Errorf("parseVersion(%q) accepted it", s)
		}
	}
}
