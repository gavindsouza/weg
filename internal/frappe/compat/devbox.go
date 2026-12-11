package compat

// DevboxPackages returns the devbox package specs for p in a fixed order:
// python, node, the package manager, MariaDB, Redis, wkhtmltopdf, then the
// tools every bench gets: process-compose at its pin and uv.
func DevboxPackages(p Profile) []string {
	return []string{
		devboxNames["python"] + "@" + p.Python,
		devboxNames["node"] + "@" + p.NodeDevbox,
		devboxNames["yarn"] + "@" + p.PackageManagerVersion,
		devboxNames["mariadb"] + "@" + p.MariaDB,
		devboxNames["redis"] + "@" + p.Redis,
		devboxNames["wkhtmltopdf"] + "@" + p.Wkhtmltopdf,
		devboxNames["process-compose"] + "@" + ProcessComposePin(),
		devboxNames["uv"] + "@" + tools["uv"],
	}
}
