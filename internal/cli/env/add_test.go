package env

import (
	"testing"

	"github.com/gavindsouza/weg/internal/files/wegtoml"
)

func TestAppSpec(t *testing.T) {
	tests := []struct {
		name     string
		opts     AddOptions
		wantName string
		want     wegtoml.AppSettings
		wantErr  bool
	}{
		{
			"url argument",
			AddOptions{App: "https://github.com/frappe/erpnext.git", Branch: "version-15"},
			"erpnext",
			wegtoml.AppSettings{URL: "https://github.com/frappe/erpnext.git", Branch: "version-15"},
			false,
		},
		{
			"ssh argument",
			AddOptions{App: "git@github.com:frappe/hrms.git"},
			"hrms",
			wegtoml.AppSettings{URL: "git@github.com:frappe/hrms.git"},
			false,
		},
		{
			"owner/repo",
			AddOptions{App: "frappe/payments"},
			"payments",
			wegtoml.AppSettings{URL: "https://github.com/frappe/payments"},
			false,
		},
		{"name and url", AddOptions{App: "shop", URL: "../shop"}, "shop", wegtoml.AppSettings{URL: "../shop"}, false},
		{"name and path", AddOptions{App: "shop", Path: "../shop"}, "shop", wegtoml.AppSettings{Path: "../shop"}, false},
		{"a name alone", AddOptions{App: "shop"}, "", wegtoml.AppSettings{}, true},
		{"url twice", AddOptions{App: "https://x.test/a/b", URL: "https://x.test/a/c"}, "", wegtoml.AppSettings{}, true},
		{"path and url", AddOptions{App: "shop", URL: "../a", Path: "../b"}, "", wegtoml.AppSettings{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, app, err := appSpec(&tt.opts)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if name != tt.wantName || app != tt.want {
				t.Errorf("= %q %+v, want %q %+v", name, app, tt.wantName, tt.want)
			}
		})
	}
}
