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
