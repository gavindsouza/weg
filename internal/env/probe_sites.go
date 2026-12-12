package env

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/siteconfig"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// checkSiteConfigs refuses a [[sites]] config key new-site owns: the
// database credentials.
func checkSiteConfigs(b Bench) error {
	for i, site := range b.Config.Sites {
		for _, key := range slices.Sorted(maps.Keys(site.Config)) {
			if strings.HasPrefix(key, "db_") {
				return errs.Usage(errs.CodeConfig, fmt.Sprintf(
					"sites[%d].config: %q is set by new-site and cannot be overridden", i, key))
			}
		}
	}
	return nil
}

// sites: each site exists, holds its configured keys and has its apps
// installed. The database is started first when a step needs it.
func (p *prober) sites() error {
	steps := p.migrations()
	for _, site := range p.b.Config.Sites {
		s, err := p.site(site)
		if err != nil {
			return err
		}
		steps = append(steps, s...)
	}
	if slices.ContainsFunc(steps, func(s Step) bool { return s.Kind.needsDB() }) {
		p.add(KindStartDB, "", "the site steps below need MariaDB and Redis")
	}
	p.plan.Steps = append(p.plan.Steps, steps...)
	return nil
}

// migrations returns a migrate step for each site on disk, configured
// sites first, when the plan updates an app's code.
func (p *prober) migrations() []Step {
	if !slices.ContainsFunc(p.plan.Steps, func(s Step) bool { return s.Kind == KindUpdateApp }) {
		return nil
	}
	var names []string
	for _, site := range p.b.Config.Sites {
		names = append(names, site.Name)
	}
	for _, site := range p.st.Sites {
		if !slices.Contains(names, site) {
			names = append(names, site)
		}
	}
	var out []Step
	for _, site := range names {
		if fsutil.FileExists(p.b.siteConfigPath(site)) {
			out = append(out, Step{
				ID: string(KindMigrate) + ":" + site, Kind: KindMigrate, Target: site,
				Reason: "an app's code moves in this sync",
			})
		}
	}
	return out
}

func (p *prober) site(site wegtoml.SiteConfig) ([]Step, error) {
	var out []Step
	add := func(kind Kind, reason string) {
		out = append(out, Step{ID: string(kind) + ":" + site.Name, Kind: kind, Target: site.Name, Reason: reason})
	}
	path := p.b.siteConfigPath(site.Name)
	created := !fsutil.FileExists(path)
	if created {
		add(KindNewSite, "sites/"+site.Name+"/site_config.json is missing")
	}
	if len(site.Config) > 0 {
		have, err := siteconfig.Read(path)
		if err != nil {
			return nil, err
		}
		if differ := differingKeys(have, site.Config); len(differ) > 0 {
			add(KindSiteConfig, strings.Join(differ, ", ")+" differ from weg.toml")
		}
	}
	if missing := p.missingApps(site, created); len(missing) > 0 {
		add(KindInstallApps, strings.Join(missing, ", ")+" not installed")
	}
	return out, nil
}

// missingApps returns the site's configured apps weg has not installed on
// it, in config order. frappe comes with new-site, and excluded apps are
// skipped.
func (p *prober) missingApps(site wegtoml.SiteConfig, created bool) []string {
	var missing []string
	for _, app := range site.Apps {
		if app == frappeApp || p.b.Config.Apps[app].Excluded {
			continue
		}
		if created || !slices.Contains(p.st.SiteApps[site.Name], app) {
			missing = append(missing, app)
		}
	}
	return missing
}

// kept lists what weg created that weg.toml no longer names: sites, apps
// and apps on a site. Sync keeps them; each entry carries its removal
// command.
func kept(b Bench, st *state.State) []Kept {
	configured := map[string]wegtoml.SiteConfig{}
	for _, s := range b.Config.Sites {
		configured[s.Name] = s
	}
	out := []Kept{}
	for _, s := range st.Sites {
		if _, ok := configured[s]; !ok {
			out = append(out, Kept{Kind: KeptSite, Name: s, Command: "weg site drop " + s})
		}
	}
	for _, a := range st.Apps {
		if _, ok := b.Config.Apps[a]; !ok && a != frappeApp {
			out = append(out, Kept{Kind: KeptApp, Name: a, Command: "weg remove " + a})
		}
	}
	for _, s := range slices.Sorted(maps.Keys(st.SiteApps)) {
		if cfg, ok := configured[s]; ok {
			out = append(out, keptSiteApps(cfg, st.SiteApps[s])...)
		}
	}
	return out
}

// keptSiteApps returns the apps weg installed on a configured site that
// its apps list no longer names.
func keptSiteApps(site wegtoml.SiteConfig, installed []string) []Kept {
	var out []Kept
	for _, a := range installed {
		if a != frappeApp && !slices.Contains(site.Apps, a) {
			out = append(out, Kept{
				Kind: KeptSiteApp, Name: a, Site: site.Name,
				Command: "weg site uninstall-app " + site.Name + " " + a,
			})
		}
	}
	return out
}
