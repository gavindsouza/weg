package env

import (
	"maps"
	"path/filepath"
	"slices"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/project"
)

// frappeApp is the app every bench has, whether or not [apps] names it.
const frappeApp = "frappe"

// Bench is a project, bench or app layout, with its configuration.
type Bench struct {
	Project project.Project
	// Dir is the absolute bench root: the project root in a bench layout,
	// .weg/bench under it in an app layout.
	Dir    string
	Config wegtoml.Config
	// Apps names every app of the bench, frappe first and then the others
	// in the order the config lists them, excluded ones included. In an
	// app layout the project's own app comes right after frappe when the
	// config does not list it.
	Apps    []string
	Profile compat.Profile
	Frappe  frappe.Bench
}

// Find returns the project at or above start, bench or app layout,
// without reading its configuration, for commands such as stop that must
// work while the config is broken.
func Find(start string) (project.Project, error) {
	return project.Find(start)
}

// Open finds the project at or above start and loads its config: weg.toml
// in a bench layout, [tool.weg] in pyproject.toml in an app layout. A
// weg.toml that still carries the legacy [bench] table loads, by
// wegtoml's one rule for that table.
func Open(start string) (Bench, error) {
	p, err := Find(start)
	if err != nil {
		return Bench{}, err
	}
	cfg, apps, err := load(p)
	if err != nil {
		return Bench{}, err
	}
	profile, err := compat.Resolve(cfg.Frappe.Version)
	if err != nil {
		return Bench{}, err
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

// load reads p's config and returns it with the bench's apps, frappe
// first. In an app layout the project's own app is added when the config
// does not list it.
func load(p project.Project) (wegtoml.Config, []string, error) {
	cfg, err := wegtoml.Load(p.Config)
	if err != nil {
		return cfg, nil, err
	}
	order, err := wegtoml.AppOrder(p.Config)
	if err != nil {
		return cfg, nil, err
	}
	apps := []string{frappeApp}
	for _, name := range order {
		if name != frappeApp {
			apps = append(apps, name)
		}
	}
	if p.Layout != project.App {
		return cfg, apps, nil
	}
	name, err := ownApp(p, &cfg)
	if err != nil {
		return cfg, nil, err
	}
	if name != "" {
		apps = slices.Insert(apps, 1, name)
	}
	return cfg, apps, nil
}

// ownApp makes sure an app layout's config has the project's own app: an
// [apps.<name>] whose path is the project root. When none has, it adds
// one to cfg named after the pyproject's [project] name as a module
// (wegtoml's ProjectApp), with path ".", and returns that name.
func ownApp(p project.Project, cfg *wegtoml.Config) (string, error) {
	for _, name := range slices.Sorted(maps.Keys(cfg.Apps)) {
		if path := cfg.Apps[name].Path; path != "" && sameDir(resolve(p.Root, path), p.Root) {
			return "", nil
		}
	}
	name := cfg.ProjectApp()
	if name == "" {
		return "", errs.Usage(errs.CodeConfig, p.Config+" has no [project] name and no [tool.weg.apps.<name>] "+
			"with path = \".\"; weg cannot tell which app the project is")
	}
	if _, ok := cfg.Apps[name]; ok || name == frappeApp {
		return "", errs.Usage(errs.CodeConfig, p.Config+": [tool.weg.apps."+name+"] names the project's own app "+
			"but its path is not the project root; set path = \".\"")
	}
	if cfg.Apps == nil {
		cfg.Apps = map[string]wegtoml.AppSettings{}
	}
	cfg.Apps[name] = wegtoml.AppSettings{Path: "."}
	return name, nil
}

// OwnApp returns an app layout's own app, the one linked to the project
// root; a bench layout has none, and so returns "".
func (b Bench) OwnApp() string {
	for _, name := range b.Apps {
		if b.isOwnApp(name) {
			return name
		}
	}
	return ""
}

// isOwnApp reports whether app is an app layout's own app, the one linked
// to the project root.
func (b Bench) isOwnApp(app string) bool {
	target := b.linkTarget(app)
	return b.Project.Layout == project.App && target != "" && sameDir(target, b.Project.Root)
}

// resolve returns path taken from root when it is relative.
func resolve(root, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(root, path)
}

// sameDir reports whether a and b name the same directory once their
// symlinks are resolved; a path that cannot be resolved is compared as
// written.
func sameDir(a, b string) bool {
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	return a == b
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
