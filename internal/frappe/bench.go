package frappe

import (
	"path/filepath"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/project"
)

// SiteEnv names the environment variable that picks the site when --site
// is not given.
const SiteEnv = "WEG_SITE"

// Bench is a local bench and how to reach its Python.
type Bench struct {
	// Dir is the absolute bench root, the directory that holds env/ and
	// sites/.
	Dir string
	// Wrapper is the argv prefix every bench process starts behind:
	// devbox run -c <Dir> -- when the bench has a devbox.json, else nil.
	Wrapper []string
}

// BenchAt describes the bench rooted at dir. It checks nothing, so it
// also describes a bench sync has not built yet.
func BenchAt(dir string) Bench {
	b := Bench{Dir: dir}
	if fsutil.FileExists(filepath.Join(dir, "devbox.json")) {
		b.Wrapper = []string{"devbox", "run", "-c", dir, "--"}
	}
	return b
}

// Python returns the path of the bench's interpreter.
func (b Bench) Python() string {
	return filepath.Join(b.Dir, "env", "bin", "python")
}

// SitesDir returns the bench's sites directory, where Frappe runs.
func (b Bench) SitesDir() string {
	return filepath.Join(b.Dir, "sites")
}

// ResolveBench finds the project at or above start, bench or app layout,
// and returns its bench. A bench without env/bin/python is a failure that
// points at weg sync.
func ResolveBench(start string) (Bench, project.Project, error) {
	p, err := project.Find(start)
	if err != nil {
		return Bench{}, project.Project{}, err
	}
	b := BenchAt(p.BenchDir)
	interpreter := b.Python()
	if !fsutil.FileExists(interpreter) {
		return Bench{}, project.Project{}, errs.Failure(errs.CodeConfig,
			"no bench environment at "+interpreter, nil).WithHint("weg sync")
	}
	return b, p, nil
}

// ResolveSite picks the site a local command acts on: flag, then WEG_SITE,
// then the [[sites]] entry with default = true, then the only [[sites]]
// entry. The chosen site must have a site_config.json under the bench's
// sites directory.
func ResolveSite(p project.Project, b Bench, flag string, getenv func(string) string) (string, error) {
	site, err := chooseSite(p, flag, getenv)
	if err != nil {
		return "", err
	}
	if site != filepath.Base(site) || strings.HasPrefix(site, ".") {
		return "", errs.Usage(errs.CodeUsage, "site name "+site+" is not a directory name under sites/")
	}
	config := filepath.Join(b.SitesDir(), site, "site_config.json")
	if !fsutil.FileExists(config) {
		return "", errs.Usage(errs.CodeSiteMissing, "site "+site+" has no "+config)
	}
	return site, nil
}

func chooseSite(p project.Project, flag string, getenv func(string) string) (string, error) {
	if flag != "" {
		return flag, nil
	}
	if env := getenv(SiteEnv); env != "" {
		return env, nil
	}
	sites, err := wegtoml.LoadSites(p.Config)
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(sites))
	for _, s := range sites {
		if s.DefaultSite {
			return s.Name, nil
		}
		names = append(names, s.Name)
	}
	switch len(names) {
	case 0:
		return "", errs.Usage(errs.CodeNoSite,
			filepath.Base(p.Config)+" lists no site; name one with --site or "+SiteEnv)
	case 1:
		return names[0], nil
	default:
		return "", errs.Usage(errs.CodeNoSite, "no default site among "+strings.Join(names, ", ")+
			"; name one with --site or "+SiteEnv+", or set default = true on one")
	}
}
