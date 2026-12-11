package apptest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	clienv "github.com/gavindsouza/weg/internal/cli/env"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/project"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/scaffold"
	"github.com/gavindsouza/weg/internal/services"
)

// frappeApp is the app every bench has.
const frappeApp = "frappe"

// VersionResult is one Frappe version's entry in the --json output of
// test --frappe.
type VersionResult struct {
	Frappe   int    `json:"frappe"`
	Bench    string `json:"bench"`
	ExitCode int    `json:"exit_code"`
	Passed   bool   `json:"passed"`
}

// checkVersions refuses a --frappe list with a version weg does not
// support or one listed twice, and the flags that make no sense with it
// or without it.
func checkVersions(o *TestOptions) error {
	if len(o.Frappe) == 0 {
		if o.Remove {
			return errs.Usage(errs.CodeUsage, "--rm removes the benches --frappe builds; name the versions with --frappe")
		}
		return nil
	}
	if o.Site != "" {
		return errs.Usage(errs.CodeUsage, "--site does not go with --frappe: each test bench has its own site")
	}
	seen := map[int]bool{}
	for _, major := range o.Frappe {
		if _, err := compat.Resolve(strconv.Itoa(major)); err != nil {
			return err
		}
		if seen[major] {
			return errs.Usage(errs.CodeUsage, "--frappe lists "+strconv.Itoa(major)+" twice")
		}
		seen[major] = true
	}
	return nil
}

// runVersions runs app's tests against each --frappe version in order,
// each in its own bench under .weg/test, and goes on after a failure
// unless --failfast. It prints a summary on stderr, the results under
// --json, and returns the first failure.
func (o *TestOptions) runVersions(ctx context.Context, b env.Bench, app string) error {
	w := o.progress()
	var (
		results []VersionResult
		first   error
	)
	for _, major := range o.Frappe {
		res, err := o.testVersion(ctx, b, app, major)
		if ctx.Err() != nil {
			return err
		}
		results = append(results, res)
		if err != nil && first == nil {
			first = err
		}
		if err != nil && o.Tests.Failfast {
			break
		}
	}
	summarize(w, results)
	if o.Output.JSON || o.Output.JQ != "" {
		if err := result.Write(o.IO, results, o.Output); err != nil {
			return err
		}
	}
	return first
}

// summarize writes one line per version to w: passed, or failed with the
// run's exit status.
func summarize(w io.Writer, results []VersionResult) {
	for _, r := range results {
		if r.Passed {
			notef(w, "frappe %d: passed\n", r.Frappe)
		} else {
			notef(w, "frappe %d: failed (exit %d)\n", r.Frappe, r.ExitCode)
		}
	}
}

// testVersion builds or reuses the test bench for major, runs app's tests
// in it and stops its services; with --rm it then removes the bench.
func (o *TestOptions) testVersion(ctx context.Context, b env.Bench, app string, major int) (VersionResult, error) {
	w := o.progress()
	dir := testBenchDir(b, major)
	res := VersionResult{Frappe: major, Bench: dir}
	notef(w, "Testing %s against Frappe %d in %s\n", app, major, dir)
	stopped, err := o.testIn(ctx, b, app, major, dir)
	res.Passed = err == nil
	if code, ran := exitCode(ctx, err); ran {
		res.ExitCode = code
	} else {
		res.ExitCode = errs.ExitCode(err)
		notef(w, "frappe %d: %v\n", major, err)
	}
	if !o.Remove {
		return res, err
	}
	if !stopped {
		notef(w, "Kept %s: its services did not stop\n", dir)
		return res, err
	}
	if rerr := fsutil.RemoveAll(dir); rerr != nil {
		return res, errors.Join(err, errs.Failure(errs.CodeFailure, "remove "+dir, rerr))
	}
	notef(w, "Removed %s\n", dir)
	return res, err
}

// testIn writes the test bench's weg.toml into dir, reconciles the bench
// with its plan on stderr, runs the tests the way a single run does and
// stops the bench's services. It reports whether the services are down.
func (o *TestOptions) testIn(ctx context.Context, b env.Bench, app string, major int, dir string) (bool, error) {
	data, err := testBenchData(b, app, major)
	if err != nil {
		return true, err
	}
	toml, err := scaffold.TestBench(data)
	if err != nil {
		return true, err
	}
	if err = writeIfChanged(filepath.Join(dir, "weg.toml"), toml); err != nil {
		return true, err
	}
	tb, err := env.Open(dir)
	if err != nil {
		return true, err
	}
	runErr := o.reconcileAndRun(ctx, tb, app)
	w := o.progress()
	sb := services.Bench{Root: tb.Project.Root, Dir: tb.Dir}
	if _, serr := services.Stop(context.WithoutCancel(ctx), o.Runner, sb, services.StopOptions{Progress: w}); serr != nil {
		notef(w, "The services of %s did not stop: %v; weg stop in that directory stops them\n", dir, serr)
		if runErr == nil {
			runErr = serr
		}
		return false, runErr
	}
	return true, runErr
}

// reconcileAndRun brings the test bench tb up to date and runs app's
// tests on its site.
func (o *TestOptions) reconcileAndRun(ctx context.Context, tb env.Bench, app string) error {
	sync := &clienv.SyncOptions{IO: cmdutil.PlanStreams(o.IO), Runner: o.Runner, Chatter: o.Chatter}
	if err := clienv.Reconcile(ctx, sync, tb); err != nil {
		return err
	}
	site, err := frappe.ResolveSite(tb.Project, tb.Frappe, "", func(string) string { return "" })
	if err != nil {
		return err
	}
	return o.runSuite(ctx, tb, app, site)
}

// testBenchDir is where the test bench for major lives: .weg/test/<major>
// under the project root.
func testBenchDir(b env.Bench, major int) string {
	return filepath.Join(b.Project.Root, ".weg", "test", strconv.Itoa(major))
}

// testBenchData describes the test bench for major: frappe from the
// project's url on major's branch, app linked from where its code is,
// and every other app the project's default site installs, cloned from
// its url. An app on a Frappe version branch moves to major's; any other
// branch is kept.
func testBenchData(b env.Bench, app string, major int) (scaffold.TestBenchData, error) {
	p, err := compat.Lookup(major)
	if err != nil {
		return scaffold.TestBenchData{}, err
	}
	appPath, err := appSource(b, app)
	if err != nil {
		return scaffold.TestBenchData{}, err
	}
	d := scaffold.TestBenchData{
		Frappe:    major,
		Database:  b.Config.Frappe.Database,
		FrappeURL: cloneSource(b.Config.Apps[frappeApp].URL, b.Dir),
		AppName:   app,
		AppPath:   appPath,
	}
	for _, name := range defaultSiteApps(b.Config) {
		if module(name) == frappeApp || module(name) == module(app) {
			continue
		}
		a := b.Config.Apps[name]
		if a.Excluded {
			continue
		}
		if a.URL == "" {
			return scaffold.TestBenchData{}, errs.Usage(errs.CodeConfig, fmt.Sprintf(
				"the default site installs %s, which has no url; a test bench clones every app but the one "+
					"under test, so give apps.%s a url", name, name))
		}
		branch := a.Branch
		if compat.IsVersionBranch(branch) {
			branch = p.Branch
		}
		d.Others = append(d.Others, scaffold.BenchApp{Name: name, URL: cloneSource(a.URL, b.Dir), Branch: branch})
	}
	return d, nil
}

// appSource returns the real path of app's code: the project root for an
// app layout's own app, else where apps/<app> in the bench leads.
func appSource(b env.Bench, app string) (string, error) {
	if b.Project.Layout == project.App && app == b.OwnApp() {
		return b.Project.Root, nil
	}
	dir := filepath.Join(b.Dir, "apps", app)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", errs.Usage(errs.CodeConfig, dir+" cannot be read ("+err.Error()+"); weg sync fetches it")
	}
	return resolved, nil
}

// defaultSiteApps returns the apps the config's default site installs:
// the site marked default, else the only site.
func defaultSiteApps(cfg wegtoml.Config) []string {
	for _, s := range cfg.Sites {
		if s.DefaultSite {
			return s.Apps
		}
	}
	if len(cfg.Sites) == 1 {
		return cfg.Sites[0].Apps
	}
	return nil
}

// cloneSource returns url as a test bench can clone it. git reads a
// relative local path from the directory it clones in, which for the
// project is its bench, so such a path is made absolute from benchDir.
// Anything else, empty included, is returned as it is.
func cloneSource(url, benchDir string) string {
	if !localRelative(url) {
		return url
	}
	return filepath.Join(benchDir, url)
}

// localRelative reports whether git reads url as a relative local path:
// not empty, not absolute, no scheme, and no host: prefix the way scp
// writes one, which git takes from a colon before any slash.
func localRelative(url string) bool {
	if url == "" || filepath.IsAbs(url) || strings.Contains(url, "://") {
		return false
	}
	colon := strings.IndexByte(url, ':')
	if colon < 0 {
		return true
	}
	slash := strings.IndexByte(url, '/')
	return slash >= 0 && slash < colon
}

// writeIfChanged writes data to path unless the file already holds it,
// so a reused test bench keeps its weg.toml untouched.
func writeIfChanged(path string, data []byte) error {
	have, err := os.ReadFile(filepath.Clean(path))
	switch {
	case err == nil && bytes.Equal(have, data):
		return nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return errs.Failure(errs.CodeFailure, "read "+path, err)
	}
	if err = fsutil.MkdirAll(filepath.Dir(path)); err != nil {
		return errs.Failure(errs.CodeFailure, "create "+filepath.Dir(path), err)
	}
	if err = fsutil.AtomicWrite(path, data, 0o644); err != nil {
		return errs.Failure(errs.CodeFailure, "write "+path, err)
	}
	return nil
}
