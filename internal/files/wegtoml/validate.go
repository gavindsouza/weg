package wegtoml

import (
	"fmt"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe/compat"
)

// frappeApp is the one app a project always has, so it needs no url or path.
const frappeApp = "frappe"

// Validate checks the values Decode leaves alone. Each error names the key.
// A site's apps must be frappe, an [apps] table or, in an app layout, the
// project's own app (see Config.ProjectApp).
func Validate(cfg Config) error {
	if _, err := compat.Resolve(cfg.Frappe.Version); err != nil {
		return invalid("frappe.version: %v", err)
	}
	for name, app := range cfg.Apps {
		if name != frappeApp && app.URL == "" && app.Path == "" {
			return invalid("apps.%s: needs a url or a path", name)
		}
	}
	return validateSites(cfg)
}

func validateSites(cfg Config) error {
	seen := map[string]bool{}
	defaults := 0
	for i, site := range cfg.Sites {
		if site.Name == "" {
			return invalid("sites[%d].name: must not be empty", i)
		}
		if seen[site.Name] {
			return invalid("sites[%d].name: %q is listed twice", i, site.Name)
		}
		seen[site.Name] = true
		if site.DefaultSite {
			defaults++
		}
		if defaults > 1 {
			return invalid("sites[%d].default: only one site can be the default", i)
		}
		if err := validateSiteApps(cfg, i); err != nil {
			return err
		}
	}
	return nil
}

func validateSiteApps(cfg Config, i int) error {
	for _, app := range cfg.Sites[i].Apps {
		if _, ok := cfg.Apps[app]; !ok && app != frappeApp && app != cfg.project {
			return invalid("sites[%d].apps: %q is not in [apps]", i, app)
		}
	}
	return nil
}

func invalid(format string, args ...any) error {
	return errs.Usage(errs.CodeConfig, fmt.Sprintf(format, args...))
}
