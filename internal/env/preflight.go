package env

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/pyproject"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
)

// The disk a Frappe version change needs besides the backups, in bytes.
// The environment, node_modules and assets sizes were measured once, on a
// tiny bench with ERPNext in phase 0 (ADR 0014); real benches differ. The
// margin is not measured: it is headroom for whatever the change writes
// beyond those.
const (
	versionChangeEnvBytes    = 1_400_000_000
	versionChangeNodeBytes   = 450_000_000
	versionChangeAssetsBytes = 200_000_000
	versionChangeMarginBytes = 2_000_000_000
)

// The package manager weg sets up; a profile that names another cannot be
// changed to.
const (
	packageManager        = "yarn"
	packageManagerVersion = "1"
)

// Report is what the preflight of a version change found. Any failure
// stops the change before anything is touched; warnings do not.
type Report struct {
	Failures []string `json:"failures"`
	Warnings []string `json:"warnings"`
}

// Preflight checks that bench b can change from Frappe profile from to
// profile to, before anything moves. It runs ADR 0014's checks in order:
// every app is clean, every app's target branch exists, the disk has room,
// the target branches admit to's Python and Node, the apps'
// frappe-dependencies hold, to resolves to a toolchain weg sets up, and no
// site's migrate lock is held; a MariaDB outside to's range warns. The only
// write is each app's shallow fetch of its target branch into FETCH_HEAD;
// nothing is switched. When any check fails, the error is a refusal with
// code preflight_failed that lists them.
func Preflight(ctx context.Context, r run.Runner, b Bench, from, to compat.Profile) (Report, error) {
	pf := &preflight{ctx: ctx, r: r, b: b, from: from, to: to, free: freeBytes}
	return pf.run()
}

type preflight struct {
	ctx  context.Context
	r    run.Runner
	b    Bench
	from compat.Profile
	to   compat.Profile
	// free returns the bytes free to an unprivileged user on dir's file
	// system.
	free func(dir string) (uint64, error)
	rep  Report
	// apps are the apps whose code the change reads: included git
	// checkouts that passed the clean check.
	apps []string
	// at maps an app to the commit its target was read at: FETCH_HEAD
	// after the fetch, or HEAD for a path app, which is never switched.
	at map[string]string
	// projects maps an app to its pyproject.toml at its target.
	projects map[string]pyproject.Info
}

func (pf *preflight) run() (Report, error) {
	pf.at = map[string]string{}
	pf.projects = map[string]pyproject.Info{}
	checks := []func() error{
		pf.clean, pf.branches, pf.disk, pf.toolchain, pf.dependencies, pf.profile, pf.migrateLocks, pf.mariadb,
	}
	for _, check := range checks {
		if err := pf.ctx.Err(); err != nil {
			return pf.rep, fmt.Errorf("the version change preflight stopped: %w", err)
		}
		if err := check(); err != nil {
			return pf.rep, err
		}
	}
	// A check whose tool was stopped by an interrupt reads as a failure.
	if err := pf.ctx.Err(); err != nil {
		return pf.rep, fmt.Errorf("the version change preflight stopped: %w", err)
	}
	if len(pf.rep.Failures) == 0 {
		return pf.rep, nil
	}
	return pf.rep, errs.Refused(errs.CodePreflightFailed, fmt.Sprintf(
		"the change from Frappe v%d to v%d cannot start; nothing was changed:\n  - %s",
		pf.from.Major, pf.to.Major, strings.Join(pf.rep.Failures, "\n  - ")))
}

func (pf *preflight) fail(format string, args ...any) {
	pf.rep.Failures = append(pf.rep.Failures, fmt.Sprintf(format, args...))
}

func (pf *preflight) warn(format string, args ...any) {
	pf.rep.Warnings = append(pf.rep.Warnings, fmt.Sprintf(format, args...))
}

func (pf *preflight) git(app string, args ...string) (string, error) {
	return gitOutput(pf.ctx, pf.r, pf.b, app, args...)
}

// clean: every app's git status is empty, untracked files included.
func (pf *preflight) clean() error {
	for _, app := range pf.b.included() {
		if !exists(filepath.Join(pf.b.appDir(app), ".git")) {
			if pf.b.linkTarget(app) != "" {
				pf.warn("apps/%s is not a git checkout; its code is not checked", app)
				continue
			}
			pf.fail("apps/%s is not a git checkout; run weg sync on Frappe v%d first", app, pf.from.Major)
			continue
		}
		out, err := pf.git(app, "status", "--porcelain", "--untracked-files=all")
		if err != nil {
			pf.fail("apps/%s: %v", app, err)
			continue
		}
		if out != "" {
			pf.fail("apps/%s has uncommitted changes: %s", app, listed(strings.Split(out, "\n")))
			continue
		}
		pf.apps = append(pf.apps, app)
	}
	return nil
}

// listed joins the first ten of lines, trimmed, and counts the rest.
func listed(lines []string) string {
	const most = 10
	var out []string
	for i, l := range lines {
		if i == most {
			out = append(out, fmt.Sprintf("and %d more", len(lines)-most))
			break
		}
		out = append(out, strings.TrimSpace(l))
	}
	return strings.Join(out, ", ")
}

// branches: each cloned app's target branch exists on origin. It is
// fetched shallow into FETCH_HEAD and not switched to. A path app is read
// at HEAD.
func (pf *preflight) branches() error {
	for _, app := range pf.apps {
		ref := "HEAD"
		if pf.b.linkTarget(app) == "" {
			branch := versionBranch(pf.b, app)
			if _, err := pf.git(app, "fetch", "--depth", "1", "origin", branch); err != nil {
				pf.fail("apps/%s: branch %s could not be fetched from origin: %v", app, branch, err)
				continue
			}
			ref = "FETCH_HEAD"
		}
		commit, err := pf.git(app, "rev-parse", ref)
		if err != nil {
			pf.fail("apps/%s: %v", app, err)
			continue
		}
		pf.at[app] = commit
	}
	return nil
}

// target names where app is read, for messages.
func (pf *preflight) target(app string) string {
	if pf.b.linkTarget(app) != "" {
		return "apps/" + app
	}
	return "apps/" + app + " at " + versionBranch(pf.b, app)
}

// disk: the bench's file system has room for the backups, the new
// environment, node_modules and assets, plus the margin.
func (pf *preflight) disk() error {
	need := uint64(versionChangeEnvBytes + versionChangeNodeBytes + versionChangeAssetsBytes + versionChangeMarginBytes)
	for _, site := range diskSites(pf.b) {
		need += treeBytes(filepath.Join(pf.b.Frappe.SitesDir(), site))
	}
	free, err := pf.free(pf.b.Dir)
	if err != nil {
		return errs.Failure(errs.CodeFailure, "read the free disk space of "+pf.b.Dir, err)
	}
	if free < need {
		pf.fail("the change needs about %s free on the bench's disk and %s is free", gigabytes(need), gigabytes(free))
	}
	return nil
}

// treeBytes sums the sizes of the regular files under dir, without
// following links. What cannot be read counts as nothing.
func treeBytes(dir string) uint64 {
	var total uint64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			total += fileBytes(d)
		}
		return nil
	})
	return total
}

func fileBytes(d fs.DirEntry) uint64 {
	info, err := d.Info()
	if err != nil {
		return 0
	}
	if size := info.Size(); size > 0 {
		return uint64(size)
	}
	return 0
}

func gigabytes(n uint64) string {
	return strconv.FormatFloat(float64(n)/1e9, 'f', 1, 64) + " GB"
}

// toolchain: at each app's target, requires-python admits to's Python and
// engines.node admits to's Node. A missing engines passes.
func (pf *preflight) toolchain() error {
	for _, app := range pf.apps {
		at, ok := pf.at[app]
		if !ok {
			continue
		}
		pf.python(app, at)
		pf.node(app, at)
	}
	return nil
}

func (pf *preflight) python(app, at string) {
	src, err := pf.git(app, "show", at+":pyproject.toml")
	if err != nil {
		pf.warn("%s has no pyproject.toml; its Python versions are not checked", pf.target(app))
		return
	}
	info, err := pyproject.Decode([]byte(src))
	if err != nil {
		pf.fail("%s: %v", pf.target(app), err)
		return
	}
	pf.projects[app] = info
	if info.RequiresPython == "" {
		return
	}
	pf.admits(pf.target(app)+" requires-python", info.RequiresPython, "Python", pf.to.Python)
}

func (pf *preflight) node(app, at string) {
	src, err := pf.git(app, "show", at+":package.json")
	if err != nil {
		return
	}
	var pkg struct {
		Engines struct {
			Node string `json:"node"`
		} `json:"engines"`
	}
	if err = json.Unmarshal([]byte(src), &pkg); err != nil {
		pf.fail("%s: package.json is not valid JSON: %v", pf.target(app), err)
		return
	}
	if pkg.Engines.Node == "" {
		return
	}
	pf.admits(pf.target(app)+" engines.node", pkg.Engines.Node, "Node", pf.to.Node)
}

// admits fails unless spec, read from what, admits tool's version have. A
// spec weg cannot read warns.
func (pf *preflight) admits(what, spec, tool, have string) {
	s, err := parseSpecifier(spec)
	v, ok := parseVersion(have)
	if err != nil || !ok {
		pf.warn("%s %q could not be read; %s %s is not checked against it", what, spec, tool, have)
		return
	}
	if !s.admits(v) {
		pf.fail("%s is %q, which does not admit %s %s that Frappe v%d uses", what, spec, tool, have, pf.to.Major)
	}
}

// versionPattern reads __version__ from an __init__.py as data.
var versionPattern = regexp.MustCompile(`(?m)^__version__\s*=\s*["']([^"']+)["']`)

// dependencies: every [tool.bench.frappe-dependencies] key holds against
// that app's __version__ at its target. An app without the table is
// skipped; a version or range that does not parse warns.
func (pf *preflight) dependencies() error {
	for _, app := range pf.apps {
		deps := pf.projects[app].FrappeDependencies
		for _, dep := range slices.Sorted(maps.Keys(deps)) {
			pf.dependency(app, dep, deps[dep])
		}
	}
	return nil
}

func (pf *preflight) dependency(app, dep, spec string) {
	what := fmt.Sprintf("%s needs %s %q", pf.target(app), dep, spec)
	at, ok := pf.at[dep]
	if !ok {
		pf.warn("%s; the bench has no checkout of %s to check it against", what, dep)
		return
	}
	module := strings.ReplaceAll(dep, "-", "_")
	src, err := pf.git(dep, "show", at+":"+module+"/__init__.py")
	m := versionPattern.FindStringSubmatch(src)
	if err != nil || m == nil {
		pf.warn("%s; %s has no __version__ in %s/__init__.py, so it is not checked", what, pf.target(dep), module)
		return
	}
	s, serr := parseSpecifier(spec)
	v, vok := parseVersion(m[1])
	if serr != nil || !vok {
		pf.warn("%s; %s is version %q, which could not be compared", what, pf.target(dep), m[1])
		return
	}
	if !s.admits(v) {
		pf.fail("%s; %s is version %s", what, pf.target(dep), m[1])
	}
}

// profile: weg.toml's version resolves to the to profile, and that profile
// names a toolchain weg sets up: a Python, a Node and yarn 1.
func (pf *preflight) profile() error {
	p, err := compat.Resolve(pf.b.Config.Frappe.Version)
	if err != nil {
		pf.fail("%v", err)
		return nil
	}
	to := pf.to
	if p.Major != to.Major || p.Python != to.Python || p.Node != to.Node || p.PackageManager != to.PackageManager {
		pf.fail("weg.toml's Frappe version %q does not resolve to the Frappe v%d toolchain",
			pf.b.Config.Frappe.Version, to.Major)
	}
	if to.Python == "" || to.Node == "" {
		pf.fail("the Frappe v%d profile names no Python or no Node version", to.Major)
	}
	if to.PackageManager != packageManager || to.PackageManagerVersion != packageManagerVersion {
		pf.fail("Frappe v%d uses %s %s; weg sets up %s %s only",
			to.Major, to.PackageManager, to.PackageManagerVersion, packageManager, packageManagerVersion)
	}
	return nil
}

// migrateLocks: no site's bench_migrate lock is held. Each lock file that
// exists is locked without blocking and released at once; none is created
// or deleted.
func (pf *preflight) migrateLocks() error {
	for _, site := range diskSites(pf.b) {
		path := filepath.Join(pf.b.Frappe.SitesDir(), site, "locks", "bench_migrate.lock")
		if !fsutil.FileExists(path) {
			continue
		}
		lock, ok, err := fsutil.TryLock(path)
		switch {
		case err != nil:
			pf.fail("sites/%s/locks/bench_migrate.lock could not be probed: %v", site, err)
		case !ok:
			pf.fail("a migrate is still running on %s: sites/%s/locks/bench_migrate.lock is held", site, site)
		default:
			if err = lock.Unlock(); err != nil {
				return errs.Failure(errs.CodeFailure, "release the probe of sites/"+site+"/locks/bench_migrate.lock", err)
			}
		}
	}
	return nil
}

// mariadbVersion reads "11.8.2" from mariadb --version output.
var mariadbVersion = regexp.MustCompile(`(\d+\.\d+\.\d+)-MariaDB`)

// mariadb: the MariaDB in the bench's devbox profile is in to's supported
// range, or a warning says it is not. A bench without one, or a major
// versions.toml records no range for, is skipped.
func (pf *preflight) mariadb() error {
	client := filepath.Join(pf.b.Dir, ".devbox", "nix", "profile", "default", "bin", "mariadb")
	supported := compat.MariaDBSupported(pf.to.Major)
	if supported == "" || !exists(client) {
		return nil
	}
	have, ok := pf.mariadbVersion(client)
	if !ok {
		pf.warn("the MariaDB version could not be read from mariadb --version")
		return nil
	}
	s, err := parseSpecifier(supported)
	v, _ := parseVersion(have)
	if err == nil && !s.admits(v) {
		pf.warn("MariaDB %s is outside what Frappe v%d supports (%s)", have, pf.to.Major, supported)
	}
	return nil
}

func (pf *preflight) mariadbVersion(client string) (string, bool) {
	out, err := pf.r.Output(pf.ctx, run.Cmd{Name: client, Args: []string{"--version"}, Dir: pf.b.Dir})
	if err != nil {
		return "", false
	}
	m := mariadbVersion.FindStringSubmatch(string(out))
	if m == nil {
		return "", false
	}
	return m[1], true
}
