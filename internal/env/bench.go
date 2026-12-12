package env

import (
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/project"
)

// frappeApp is the app every bench has, whether or not [apps] names it.
const frappeApp = "frappe"

// appLayout is the refusal for an app layout project.
const appLayout = "this command manages bench layouts (weg.toml); the app layout is not supported by this weg build"

// Bench is a bench layout project with its configuration.
type Bench struct {
	Project project.Project
	// Dir is the absolute bench root.
	Dir    string
	Config wegtoml.Config
	// Apps names every app of the bench, frappe first and then the others
	// in the order weg.toml lists them, excluded ones included.
	Apps    []string
	Profile compat.Profile
	Frappe  frappe.Bench
}

// Find returns the bench layout project at or above start without reading
// its configuration, for commands such as stop that must work while
// weg.toml is broken. An app layout project is a usage error.
func Find(start string) (project.Project, error) {
	p, err := project.Find(start)
	if err != nil {
		return project.Project{}, err
	}
	if p.Layout != project.Bench {
		return project.Project{}, errs.Usage(errs.CodeUsage, appLayout)
	}
	return p, nil
}

// Open finds the bench layout project at or above start and loads its
// weg.toml. A weg.toml that still carries the legacy [bench] table loads,
// by wegtoml's one rule for that table.
func Open(start string) (Bench, error) {
	p, err := Find(start)
	if err != nil {
		return Bench{}, err
	}
	cfg, err := wegtoml.Load(p.Config)
	if err != nil {
		return Bench{}, err
	}
	order, err := wegtoml.AppOrder(p.Config)
	if err != nil {
		return Bench{}, err
	}
	profile, err := compat.Resolve(cfg.Frappe.Version)
	if err != nil {
		return Bench{}, err
	}
	apps := []string{frappeApp}
	for _, name := range order {
		if name != frappeApp {
			apps = append(apps, name)
		}
	}
	return Bench{
		Project: p,
		Dir:     p.BenchDir,
		Config:  cfg,
		Apps:    apps,
		Profile: profile,
		Frappe:  frappe.BenchAt(p.BenchDir),
	}, nil
}

// included returns the apps sync handles: every app but the excluded ones.
func (b Bench) included() []string {
	var out []string
	for _, name := range b.Apps {
		if !b.Config.Apps[name].Excluded {
			out = append(out, name)
		}
	}
	return out
}

// branch returns the branch app should be on: its configured branch, or
// the profile's branch for frappe. Empty means the remote's default branch.
func (b Bench) branch(app string) string {
	if br := b.Config.Apps[app].Branch; br != "" {
		return br
	}
	if app == frappeApp {
		return b.Profile.Branch
	}
	return ""
}
