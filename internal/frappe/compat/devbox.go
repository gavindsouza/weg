package compat

// DevboxPackages returns the devbox package specs for p in a fixed order:
// python, node, the package manager, MariaDB, Redis, wkhtmltopdf.
func DevboxPackages(p Profile) []string {
	return []string{
		devboxNames["python"] + "@" + p.Python,
		devboxNames["node"] + "@" + p.Node,
		devboxNames["yarn"] + "@" + p.PackageManagerVersion,
		devboxNames["mariadb"] + "@" + p.MariaDB,
		devboxNames["redis"] + "@" + p.Redis,
		devboxNames["wkhtmltopdf"] + "@" + p.Wkhtmltopdf,
	}
}
