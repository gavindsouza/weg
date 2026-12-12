package frappe

import (
	"slices"
	"testing"
)

func TestSiteCommandArgs(t *testing.T) {
	tests := []struct {
		name string
		got  []string
		want []string
	}{
		{
			"new-site passes the legacy flags",
			NewSite("one.localhost", "adm in", "root", "p'w", "/b/.devbox/mysql.sock"),
			[]string{
				"frappe", "new-site", "one.localhost", "--admin-password=adm in",
				"--db-root-username=root", "--db-root-password=p'w", "--db-socket=/b/.devbox/mysql.sock",
			},
		},
		{
			"install-app takes module names",
			InstallApps("one.localhost", []string{"erpnext", "my-app"}),
			[]string{"frappe", "--site", "one.localhost", "install-app", "erpnext", "my_app"},
		},
		{"build", Build(), []string{"frappe", "build"}},
		{"migrate", Migrate("one.localhost"), []string{"frappe", "--site", "one.localhost", "migrate"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !slices.Equal(tt.got, tt.want) {
				t.Errorf("args = %q, want %q", tt.got, tt.want)
			}
		})
	}
}
