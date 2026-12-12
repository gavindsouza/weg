package scaffold

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/pyproject"
	"github.com/gavindsouza/weg/internal/files/siteconfig"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/run"
)

// AppFacts is what an existing app repository holds, read without running
// any of its code.
type AppFacts struct {
	// Name is [project] name of pyproject.toml.
	Name string
	// Module is the directory holding hooks.py; empty when none does.
	Module string
	// AppName is app_name from hooks.py; empty when it has none.
	AppName string
	// HasToolWeg reports whether pyproject.toml already has [tool.weg].
	HasToolWeg bool
	// Legacy is what the previous weg wrote into [tool.weg]. It is only
	// read, never written.
	Legacy pyproject.LegacyWeg
	// CIVersions are the supported Frappe majors the repository's CI
	// workflows name, ascending. develop is dropped.
	CIVersions []int
	// CIDatabases are the database services the workflows start, sorted.
	CIDatabases []string
}

var (
	// ciInlineVersionRe matches matrix include rows that pin a Frappe version
	// inline, e.g. `- {version: "15", ...}` or `- version: version-15`.
	ciInlineVersionRe = regexp.MustCompile(
		`(?m)^\s*-\s*\{?\s*(?:frappe[_-]?version|version|frappe[_-]?branch)\s*:\s*["']?([^,"\s}]+)`)
	// ciStandaloneVersionRe matches a bare version key on its own line,
	// e.g. `frappe_version: version-16` or `version: [version-15, develop]`.
	ciStandaloneVersionRe = regexp.MustCompile(`(?m)^\s*(?:frappe[_-]?version|version|frappe[_-]?branch)\s*:\s*(.+)`)
	// ciPythonVersionRe matches python-version declarations that carry a
	// literal runtime. Matrix references like ${{ matrix.python-version }}
	// do not match.
	ciPythonVersionRe = regexp.MustCompile(`python-version:\s*["']?(\d+\.\d+)`)
	// ciDBServiceRe matches database services inside a job's services block.
	ciDBServiceRe   = regexp.MustCompile(`(?m)^\s{2,8}(mariadb|postgres|sqlite):`)
	appNameRe       = regexp.MustCompile(`(?m)^\s*app_name\s*=\s*["']([^"']+)["']`)
	frappeVersionRe = regexp.MustCompile(`(?m)^\s*__version__\s*=\s*["']([^"']+)["']`)
)

func readFile(path string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return data, nil
}

// DetectApp reads what the app repository at dir holds. pyproject.toml must
// exist; hooks.py is read as text for app_name.
func DetectApp(dir string) (AppFacts, error) {
	src, err := readFile(filepath.Join(dir, "pyproject.toml"))
	if errors.Is(err, fs.ErrNotExist) {
		return AppFacts{}, errs.Usage(errs.CodeUsage,
			dir+" has no pyproject.toml; current Frappe apps ship one, so this is not an app weg can adopt")
	}
	if err != nil {
		return AppFacts{}, errs.Failure(errs.CodeConfig, "read pyproject.toml", err)
	}
	info, err := pyproject.Decode(src)
	if err != nil {
		return AppFacts{}, err
	}
	facts := AppFacts{Name: info.Name, HasToolWeg: info.HasToolWeg, Legacy: info.LegacyWeg}
	facts.Module, facts.AppName, err = findHooks(dir, info.Name)
	if err != nil {
		return AppFacts{}, err
	}
	facts.CIVersions, facts.CIDatabases = detectCI(dir)
	return facts, nil
}

// findHooks returns the directory under dir that holds hooks.py and its
// app_name. With several candidates the one named like the project wins,
// then the first by name.
func findHooks(dir, project string) (module, appName string, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", "", errs.Failure(errs.CodeConfig, "read "+dir, err)
	}
	var found []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Name() == "node_modules" {
			continue
		}
		if _, statErr := os.Stat(filepath.Join(dir, e.Name(), "hooks.py")); statErr == nil {
			found = append(found, e.Name())
		}
	}
	if len(found) == 0 {
		return "", "", nil
	}
	module = found[0]
	if want, modErr := Module(project); modErr == nil && slices.Contains(found, want) {
		module = want
	}
	data, err := readFile(filepath.Join(dir, module, "hooks.py"))
	if err != nil {
		return "", "", errs.Failure(errs.CodeConfig, "read "+module+"/hooks.py", err)
	}
	if m := appNameRe.FindSubmatch(data); m != nil {
		appName = string(m[1])
	}
	return module, appName, nil
}

// pythonToMajor maps each supported major's Python to the major, so a CI
// matrix that names only python-version rows still tells which Frappe it
// runs.
func pythonToMajor() map[string]int {
	out := map[string]int{}
	for _, m := range compat.Supported() {
		if p, err := compat.Lookup(m); err == nil {
			out[p.Python] = m
		}
	}
	return out
}

// ciScan collects what the workflows below dir name.
type ciScan struct {
	versions map[int]bool
	dbs      map[string]bool
}

// detectCI reads the workflows below dir for Frappe versions and database
// services. Both results are nil when nothing usable is found.
func detectCI(dir string) (versions []int, databases []string) {
	workflows := filepath.Join(dir, ".github", "workflows")
	entries, err := os.ReadDir(workflows)
	if err != nil {
		return nil, nil
	}
	scan := ciScan{versions: map[int]bool{}, dbs: map[string]bool{}}
	pythons := pythonToMajor()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || (!strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml")) {
			continue
		}
		if data, err := readFile(filepath.Join(workflows, name)); err == nil {
			scan.add(string(data), pythons)
		}
	}
	for _, m := range compat.Supported() {
		if scan.versions[m] {
			versions = append(versions, m)
		}
	}
	for db := range scan.dbs {
		databases = append(databases, db)
	}
	sort.Strings(databases)
	return versions, databases
}

// add records the versions and databases one workflow's text names.
func (s ciScan) add(content string, pythons map[string]int) {
	for _, re := range []*regexp.Regexp{ciInlineVersionRe, ciStandaloneVersionRe} {
		for _, m := range re.FindAllStringSubmatch(content, -1) {
			for _, token := range ciVersionsFromValue(m[1]) {
				// develop fails ParseMajor and is dropped with the unsupported.
				if major, err := compat.ParseMajor(token); err == nil && slices.Contains(compat.Supported(), major) {
					s.versions[major] = true
				}
			}
		}
	}
	for _, m := range ciPythonVersionRe.FindAllStringSubmatch(content, -1) {
		if major, ok := pythons[m[1]]; ok {
			s.versions[major] = true
		}
	}
	for _, m := range ciDBServiceRe.FindAllStringSubmatch(content, -1) {
		s.dbs[m[1]] = true
	}
}

// ciVersionTokenRe matches version tokens inside matrix values for the
// supported majors: "15", "v15", "version-15", "15.0.1" and "develop".
var ciVersionTokenRe = func() *regexp.Regexp {
	majors := make([]string, 0, len(compat.Supported()))
	for _, m := range compat.Supported() {
		majors = append(majors, strconv.Itoa(m))
	}
	return regexp.MustCompile(`(?:version-|v)?(?:` + strings.Join(majors, "|") + `)(?:\.\d+)*|develop`)
}()

// ciVersionsFromValue maps a CI matrix value to version tokens: a scalar
// ("15", "v15", "version-15", "15.0.1"), a list or a comma-joined value.
// The tokens are majors or "develop".
func ciVersionsFromValue(value string) []string {
	var out []string
	for _, m := range ciVersionTokenRe.FindAllString(strings.TrimSpace(value), -1) {
		if m == "develop" {
			out = append(out, m)
			continue
		}
		out = append(out, strings.Split(strings.TrimPrefix(strings.TrimPrefix(m, "version-"), "v"), ".")[0])
	}
	return out
}

// FoundApp is one app under a bench's apps directory.
type FoundApp struct {
	Name string
	// URL is the origin remote; empty when the app has none.
	URL string
	// Branch is the checked-out branch; empty when detached or unknown.
	Branch string
	// Path is where a symlinked app points, absolute; empty for a clone.
	Path string
}

// BenchFacts is what an existing bench directory holds.
type BenchFacts struct {
	// Frappe is the major of apps/frappe.
	Frappe int
	// Apps are the apps other than frappe, by name.
	Apps []FoundApp
	// Sites are the site directories that hold a site_config.json.
	Sites []string
	// DefaultSite is default_site of common_site_config.json; empty when
	// unset.
	DefaultSite string
}

// DetectBench reads the bench at dir. Git is asked through r for each
// cloned app's origin and branch; a failed answer leaves the field empty.
func DetectBench(ctx context.Context, r run.Runner, dir string) (BenchFacts, error) {
	major, err := frappeMajor(dir)
	if err != nil {
		return BenchFacts{}, err
	}
	apps, err := benchApps(ctx, r, dir)
	if err != nil {
		return BenchFacts{}, err
	}
	facts := BenchFacts{Frappe: major, Apps: apps, Sites: benchSites(dir)}
	common, err := siteconfig.Read(filepath.Join(dir, "sites", "common_site_config.json"))
	if err != nil {
		return BenchFacts{}, err
	}
	if s, ok := common["default_site"].(string); ok {
		facts.DefaultSite = s
	}
	return facts, nil
}

// benchApps lists every app under dir/apps except frappe.
func benchApps(ctx context.Context, r run.Runner, dir string) ([]FoundApp, error) {
	entries, err := os.ReadDir(filepath.Join(dir, "apps"))
	if err != nil {
		return nil, errs.Usage(errs.CodeUsage, dir+" has no apps directory, so it is not a bench")
	}
	var apps []FoundApp
	for _, e := range entries {
		if e.Name() == "frappe" || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		path := filepath.Join(dir, "apps", e.Name())
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			target, err := linkTarget(path)
			if err != nil {
				return nil, err
			}
			apps = append(apps, FoundApp{Name: e.Name(), Path: target})
		case e.IsDir():
			app := FoundApp{Name: e.Name(), URL: gitLine(ctx, r, path, "remote", "get-url", "origin")}
			if b := gitLine(ctx, r, path, "rev-parse", "--abbrev-ref", "HEAD"); b != "HEAD" {
				app.Branch = b
			}
			apps = append(apps, app)
		}
	}
	return apps, nil
}

// linkTarget returns where the symlink at path points, absolute.
func linkTarget(path string) (string, error) {
	target, err := os.Readlink(path)
	if err != nil {
		return "", errs.Failure(errs.CodeConfig, "read the link "+path, err)
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return target, nil
}

// benchSites lists the directories under dir/sites that hold a
// site_config.json.
func benchSites(dir string) []string {
	entries, err := os.ReadDir(filepath.Join(dir, "sites"))
	if err != nil {
		return nil
	}
	var sites []string
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "assets" {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "sites", e.Name(), "site_config.json")); err == nil {
			sites = append(sites, e.Name())
		}
	}
	return sites
}

func frappeMajor(dir string) (int, error) {
	data, err := readFile(filepath.Join(dir, "apps", "frappe", "frappe", "__init__.py"))
	if err != nil {
		return 0, errs.Usage(errs.CodeUsage,
			dir+" has no apps/frappe/frappe/__init__.py, so it is not a bench weg can adopt")
	}
	m := frappeVersionRe.FindSubmatch(data)
	if m == nil {
		return 0, errs.Failure(errs.CodeConfig, "apps/frappe/frappe/__init__.py has no __version__", nil)
	}
	return compat.ParseMajor(string(m[1]))
}

// gitLine returns the trimmed output of git -C dir args, or "" when git
// fails or prints nothing.
func gitLine(ctx context.Context, r run.Runner, dir string, args ...string) string {
	out, err := r.Output(ctx, run.Cmd{Name: "git", Args: append([]string{"-C", dir}, args...)})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// BenchDataFrom fills the bench template from f, with major as the Frappe
// the new project runs. It refuses an app with neither a remote nor a link,
// naming the weg.toml edit that settles it.
func BenchDataFrom(f BenchFacts, major int) (BenchData, error) {
	d := BenchData{Frappe: major}
	for _, a := range f.Apps {
		if a.URL == "" && a.Path == "" {
			return BenchData{}, errs.Usage(errs.CodeUsage,
				"the app "+strconv.Quote(a.Name)+" has no git remote and is not a link; add a remote to it, "+
					"or set `path` or `url` under [apps."+a.Name+"] in weg.toml")
		}
		d.Apps = append(d.Apps, BenchApp(a))
	}
	for _, s := range f.Sites {
		d.Sites = append(d.Sites, BenchSite{Name: s, Default: s == f.DefaultSite})
	}
	return d, nil
}
