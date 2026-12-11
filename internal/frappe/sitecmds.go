package frappe

import "strings"

// The bench_helper argument lists sync runs through BenchCommand. Each is a
// plain argv: the values travel as arguments, never inside Python source.

// NewSite returns the arguments that create site with adminPass as its
// Administrator password, logging in to MariaDB as rootUser with rootPass
// over the unix socket at socket.
func NewSite(site, adminPass, rootUser, rootPass, socket string) []string {
	return []string{
		"frappe", "new-site", site,
		"--admin-password=" + adminPass,
		"--db-root-username=" + rootUser,
		"--db-root-password=" + rootPass,
		"--db-socket=" + socket,
	}
}

// InstallApps returns the arguments that install apps on site. An app
// name's dashes become underscores, the module name Frappe installs by.
func InstallApps(site string, apps []string) []string {
	args := []string{"frappe", "--site", site, "install-app"}
	for _, app := range apps {
		args = append(args, strings.ReplaceAll(app, "-", "_"))
	}
	return args
}

// Build returns the arguments that build every app's assets.
func Build() []string {
	return []string{"frappe", "build"}
}

// Migrate returns the arguments that migrate site.
func Migrate(site string) []string {
	return []string{"frappe", "--site", site, "migrate"}
}

// dbRootUser is the MariaDB account restore and drop-site log in as. It
// is passed even though it is Frappe's default, because v16 asks for it on
// a terminal when the flag is missing.
const dbRootUser = "root"

// Backup returns the arguments that back up site's database and its
// public and private files into dir.
func Backup(site, dir string) []string {
	return []string{"frappe", "--site", site, "backup", "--with-files", "--backup-path=" + dir}
}

// Restore returns the arguments that restore site's database from the
// gzipped SQL dump sqlGz, logging in to MariaDB as root with rootPass,
// and extract the public and private files tars into it. An empty tar
// path is left out.
func Restore(site, sqlGz, publicTar, privateTar, rootPass string) []string {
	args := []string{
		"frappe", "--site", site, "restore", sqlGz,
		"--db-root-username=" + dbRootUser, "--db-root-password=" + rootPass,
	}
	if publicTar != "" {
		args = append(args, "--with-public-files="+publicTar)
	}
	if privateTar != "" {
		args = append(args, "--with-private-files="+privateTar)
	}
	return args
}

// DropSite returns the arguments that drop site's database and user and
// move its directory to the bench's archived/sites, logging in to MariaDB
// as root with rootPass. Frappe takes no backup of its own, because weg
// takes one first; --force acts only on that skipped backup.
func DropSite(site, rootPass string) []string {
	return []string{
		"frappe", "drop-site", site,
		"--db-root-username=" + dbRootUser, "--db-root-password=" + rootPass,
		"--no-backup", "--force",
	}
}

// UninstallApp returns the arguments that remove app and its modules from
// site without asking and without Frappe's own backup, which weg takes
// first.
func UninstallApp(site, app string) []string {
	return []string{"frappe", "--site", site, "uninstall-app", strings.ReplaceAll(app, "-", "_"), "--yes", "--no-backup"}
}

// TestArgs selects what run-tests runs. Each field is a run-tests option
// that version-15 and version-16 both take; Args go after them unchanged.
type TestArgs struct {
	App      string
	Module   string
	Doctype  string
	Tests    []string
	Failfast bool
	Coverage bool
	Args     []string
}

// RunTests returns the arguments that run a.App's tests on site. The app
// name's dashes become underscores, the module name Frappe imports.
func RunTests(site string, a TestArgs) []string {
	args := []string{"frappe", "--site", site, "run-tests", "--app", strings.ReplaceAll(a.App, "-", "_")}
	if a.Module != "" {
		args = append(args, "--module", a.Module)
	}
	if a.Doctype != "" {
		args = append(args, "--doctype", a.Doctype)
	}
	for _, t := range a.Tests {
		args = append(args, "--test", t)
	}
	if a.Failfast {
		args = append(args, "--failfast")
	}
	if a.Coverage {
		args = append(args, "--coverage")
	}
	return append(args, a.Args...)
}
