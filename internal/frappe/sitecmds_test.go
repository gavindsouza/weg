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
		// The flags below are those of frappe/commands/site.py on version-15
		// and version-16: backup, restore, drop-site and uninstall-app.
		{
			"backup takes the files into one directory",
			Backup("one.localhost", "/b/.weg/backups/one.localhost/20261208T101500Z"),
			[]string{
				"frappe", "--site", "one.localhost", "backup", "--with-files",
				"--backup-path=/b/.weg/backups/one.localhost/20261208T101500Z",
			},
		},
		{
			"restore with both file tars",
			Restore("one.localhost", "/b/x-database.sql.gz", "/b/x-files.tar", "/b/x-private-files.tar", "p w"),
			[]string{
				"frappe", "--site", "one.localhost", "restore", "/b/x-database.sql.gz",
				"--db-root-username=root", "--db-root-password=p w",
				"--with-public-files=/b/x-files.tar", "--with-private-files=/b/x-private-files.tar",
			},
		},
		{
			"restore leaves out missing tars",
			Restore("one.localhost", "/b/x-database.sql.gz", "", "", "pw"),
			[]string{
				"frappe", "--site", "one.localhost", "restore", "/b/x-database.sql.gz",
				"--db-root-username=root", "--db-root-password=pw",
			},
		},
		{
			"drop-site skips Frappe's own backup",
			DropSite("one.localhost", "-pw"),
			[]string{
				"frappe", "drop-site", "one.localhost", "--db-root-username=root", "--db-root-password=-pw",
				"--no-backup", "--force",
			},
		},
		{
			"uninstall-app takes the module name and asks nothing",
			UninstallApp("one.localhost", "my-app"),
			[]string{"frappe", "--site", "one.localhost", "uninstall-app", "my_app", "--yes", "--no-backup"},
		},
		// run-tests' --module, --doctype, --test, --failfast and --coverage
		// are options of frappe/commands/utils.py on version-15 and of
		// frappe/commands/testing.py on version-16.
		{
			"run-tests with only the app",
			RunTests("one.localhost", TestArgs{App: "my-app"}),
			[]string{"frappe", "--site", "one.localhost", "run-tests", "--app", "my_app"},
		},
		{
			"run-tests with every option and extra arguments last",
			RunTests("one.localhost", TestArgs{
				App: "my_app", Module: "my_app.tests.test_api", Doctype: "ToDo",
				Tests: []string{"test_one", "test_two"}, Failfast: true, Coverage: true,
				Args: []string{"--skip-before-tests"},
			}),
			[]string{
				"frappe", "--site", "one.localhost", "run-tests", "--app", "my_app",
				"--module", "my_app.tests.test_api", "--doctype", "ToDo",
				"--test", "test_one", "--test", "test_two", "--failfast", "--coverage", "--skip-before-tests",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !slices.Equal(tt.got, tt.want) {
				t.Errorf("args = %q, want %q", tt.got, tt.want)
			}
		})
	}
}
