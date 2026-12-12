// Package apptest holds the test command: it runs an app's tests with
// Frappe's run-tests in the app's bench and exits with their status.
package apptest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/siteconfig"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/project"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/services"
)

// TestOptions holds what test runs with.
type TestOptions struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Getenv  func(string) string
	Chatter func() cmdutil.Chatter

	Site   string
	Tests  frappe.TestArgs
	Output result.Options

	// Frappe lists the majors --frappe runs the tests against, each in
	// its own bench under .weg/test; Remove removes those benches after.
	Frappe []int
	Remove bool

	// startDB makes sure MariaDB and Redis run for the test run and
	// returns what puts them back as they were; nil starts them under the
	// bench's process-compose when it is not running.
	startDB func(ctx context.Context, b env.Bench, w io.Writer) (func(), error)
}

// TestResult is the --json output: what ran and how it ended.
type TestResult struct {
	App      string `json:"app"`
	Site     string `json:"site"`
	Frappe   string `json:"frappe"`
	ExitCode int    `json:"exit_code"`
	Passed   bool   `json:"passed"`
}

// testHelp is the long help; {versions} stands for the supported Frappe
// majors as --frappe takes them, so no version is spelled here.
const testHelp = `Run an app's tests with Frappe's run-tests in the app's bench.

In the app layout the app is the project's own; in the bench layout it is
the app whose apps/<name> holds the current directory, and --app names one
from anywhere else. The site is --site, WEG_SITE, the default site, or the
only site. A site whose site_config.json does not allow tests gets
allow_tests = 1, and weg says so.

When the bench's services are not running, test starts MariaDB and Redis
for the run and stops them afterwards, whatever the outcome. Services that
already run are left as they are.

The test output goes to stderr and weg exits with the test run's own
status, so a failing test fails weg; Ctrl-C exits 130. Arguments after --
go to run-tests unchanged. --json prints app, site, frappe, exit_code and
passed on stdout; --jq filters it. Without them stdout stays empty.

--frappe runs the tests against each Frappe version it lists, in order,
each in its own bench under .weg/test/<version>: frappe from the project's
url on that version's branch, the app linked from its code, and every
other app the default site installs on that version's branch when it is on
a version branch. The bench is built the way weg sync builds one, with its
plan on stderr, and kept for the next run, so a rerun only does what
changed; --rm removes it after its run. Its MariaDB and Redis stop when
the run ends; its web server never starts. A failed version does not stop
the next unless --failfast. A summary line per version goes to stderr, and
weg exits with the first failed run's status. --json prints one object per
version with frappe, bench, exit_code and passed.

Examples:
  weg test
  weg test --module my_app.tests.test_api --failfast
  weg test --app my_app --doctype ToDo --test test_insert
  weg test --json
  weg test --frappe {versions}
  weg test --frappe {versions} --rm --json
  weg test -- --skip-before-tests`

// testLong returns the long help with the supported majors filled in.
func testLong() string {
	majors := compat.Supported()
	list := make([]string, len(majors))
	for i, m := range majors {
		list[i] = strconv.Itoa(m)
	}
	return strings.ReplaceAll(testHelp, "{versions}", strings.Join(list, ","))
}

// NewCmdTest returns the test command. runF replaces the run, for tests of
// the flags; nil runs the tests.
func NewCmdTest(f *cmdutil.Factory, runF func(*TestOptions) error) *cobra.Command {
	opts := &TestOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv, Chatter: f.Chatter}
	cmd := &cobra.Command{
		Use:   "test [-- <run-tests args>]",
		Short: "Run an app's tests in its bench",
		Long:  testLong(),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 && cmd.ArgsLenAtDash() != 0 {
				return errs.Usage(errs.CodeUsage, fmt.Sprintf(
					"unknown argument %q for %q; pass run-tests arguments after --", args[0], cmd.CommandPath()))
			}
			opts.Tests.Args = args
			asJSON := opts.Output.JSON || opts.Output.JQ != ""
			if err := checkVersions(opts); err != nil {
				return cmdutil.JSONError(cmd, opts.IO, asJSON, err)
			}
			if runF != nil {
				return runF(opts)
			}
			ctx, stop := cmdutil.InterruptContext(cmd.Context())
			defer stop()
			return cmdutil.JSONError(cmd, opts.IO, asJSON, cmdutil.Interrupted(ctx, runTest(ctx, opts)))
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&opts.Tests.App, "app", "", "App to test (default: the project's app or the current apps/<name>)")
	fl.StringVar(&opts.Site, "site", "", "Site to run the tests on")
	fl.StringVar(&opts.Tests.Module, "module", "", "Run only the tests of this Python module")
	fl.StringVar(&opts.Tests.Doctype, "doctype", "", "Run only the tests of this DocType")
	fl.StringArrayVar(&opts.Tests.Tests, "test", nil, "Run only this test (repeatable)")
	fl.BoolVar(&opts.Tests.Failfast, "failfast", false,
		"Stop at the first error or failure, and with --frappe at the first failed version")
	fl.BoolVar(&opts.Tests.Coverage, "coverage", false, "Measure the app's code coverage")
	fl.IntSliceVar(&opts.Frappe, "frappe", nil,
		"Run the tests against each of these Frappe versions, each in its own bench under .weg/test")
	fl.BoolVar(&opts.Remove, "rm", false, "Remove the benches --frappe built once their run ends")
	fl.BoolVar(&opts.Output.JSON, "json", false, "Print the outcome as JSON")
	fl.StringVar(&opts.Output.JQ, "jq", "", "Filter the JSON outcome with a jq expression (implies --json)")
	return cmd
}

func runTest(ctx context.Context, o *TestOptions) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return errs.Failure(errs.CodeFailure, "read the current directory", err)
	}
	app, err := chooseApp(b, o.Tests.App, cwd)
	if err != nil {
		return err
	}
	if len(o.Frappe) > 0 {
		// Each version gets its own bench, so the project's own need not
		// be built.
		return o.runVersions(ctx, b, app)
	}
	if _, _, err = frappe.ResolveBench("."); err != nil {
		return err
	}
	site, err := frappe.ResolveSite(b.Project, b.Frappe, o.Site, o.Getenv)
	if err != nil {
		return err
	}
	runErr := o.runSuite(ctx, b, app, site)
	code, ran := exitCode(ctx, runErr)
	asJSON := o.Output.JSON || o.Output.JQ != ""
	if !ran || !asJSON {
		return runErr
	}
	res := TestResult{App: app, Site: site, Frappe: b.Config.Frappe.Version, ExitCode: code, Passed: code == 0}
	if err = result.Write(o.IO, res, o.Output); err != nil {
		return err
	}
	return runErr
}

// runSuite runs app's tests on site in b with MariaDB and Redis up, and
// returns the test run's outcome: nil, its exit status as an error, or
// what kept it from running.
func (o *TestOptions) runSuite(ctx context.Context, b env.Bench, app, site string) error {
	w := o.progress()
	if err := allowTests(b, site, w); err != nil {
		return err
	}
	startDB := o.startDB
	if startDB == nil {
		startDB = o.startDatabases
	}
	restore, err := startDB(ctx, b, w)
	if err != nil {
		return err
	}
	defer restore()

	args := o.Tests
	args.App = app
	cmd, err := frappe.BenchCommand("", b.Dir, frappe.RunTests(site, args))
	if err != nil {
		return err
	}
	// Frappe 15's run-tests exits 0 after failed tests unless CI is set
	// (frappe/commands/utils.py on version-15); 16 exits 1 either way. In
	// both, run-tests reads CI otherwise only to skip the allow_tests check
	// that allowTests has already passed. The last CI in Env wins.
	cmd.Env = append(cmd.Env, "CI=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = o.IO.In, o.IO.ErrOut, o.IO.ErrOut
	cmd.Foreground = true
	return frappe.ExitStatus(o.Runner.Run(ctx, cmd))
}

// exitCode returns the test run's exit status, and false when it did not
// end on its own: it could not start, or Ctrl-C ended it.
func exitCode(ctx context.Context, err error) (int, bool) {
	if ctx.Err() != nil {
		return 0, false
	}
	if err == nil {
		return 0, true
	}
	var e *errs.Error
	if errors.As(err, &e) && e.Code == errs.CodeExitStatus {
		return e.Exit, true
	}
	return 0, false
}

// progress returns where notes go: standard error, or nowhere under -q.
func (o *TestOptions) progress() io.Writer {
	if o.Chatter != nil && o.Chatter().Quiet {
		return nil
	}
	return o.IO.ErrOut
}

// notef writes one note to w, a writer from progress.
func notef(w io.Writer, format string, args ...any) {
	if w != nil {
		_, _ = fmt.Fprintf(w, format, args...)
	}
}

// chooseApp returns the app to test: flag when set, which must be one of
// the bench's apps; else the app layout's own app; else, in a bench
// layout, the app whose apps/<name> holds cwd.
func chooseApp(b env.Bench, flag, cwd string) (string, error) {
	if flag != "" {
		for _, name := range b.Apps {
			if module(name) == module(flag) {
				return name, nil
			}
		}
		return "", errs.Usage(errs.CodeUsage, fmt.Sprintf(
			"the bench has no app %s; its apps are %s", flag, strings.Join(b.Apps, ", ")))
	}
	if b.Project.Layout == project.App {
		if own := b.OwnApp(); own != "" {
			return own, nil
		}
	}
	for _, name := range b.Apps {
		if holds(filepath.Join(b.Dir, "apps", name), cwd) {
			return name, nil
		}
	}
	return "", errs.Usage(errs.CodeUsage, fmt.Sprintf(
		"name the app to test with --app, or run weg test inside apps/<name>; the bench's apps are %s",
		strings.Join(b.Apps, ", ")))
}

// module returns an app name as Frappe's module name.
func module(app string) string {
	return strings.ReplaceAll(app, "-", "_")
}

// holds reports whether dir, as written or with its symlinks resolved,
// is cwd or one of its parents.
func holds(dir, cwd string) bool {
	cwds := []string{cwd}
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwds = append(cwds, resolved)
	}
	dirs := []string{dir}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dirs = append(dirs, resolved)
	}
	for _, d := range dirs {
		for _, c := range cwds {
			if within(d, c) {
				return true
			}
		}
	}
	return false
}

// within reports whether path is dir or below it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// allowTests sets allow_tests in site's site_config.json unless a truthy
// value is there already, since Frappe refuses to run tests without it.
func allowTests(b env.Bench, site string, w io.Writer) error {
	path := filepath.Join(b.Frappe.SitesDir(), site, "site_config.json")
	cfg, err := siteconfig.Read(path)
	if err != nil {
		return err
	}
	if truthy(cfg["allow_tests"]) {
		return nil
	}
	if _, err = siteconfig.Merge(path, map[string]any{"allow_tests": 1}); err != nil {
		return err
	}
	notef(w, "Set allow_tests = 1 in %s, so Frappe runs tests on %s\n", path, site)
	return nil
}

// truthy reports whether v, a decoded JSON value, is true the way Python
// reads it: Frappe checks allow_tests with a plain if.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}

// startDatabases starts MariaDB and Redis under the bench's
// process-compose when it is not running, and returns what stops it again.
// A running process-compose is left as it is. Either way it returns once
// MariaDB accepts connections: a test run against a database that does
// not answer yet would fail for code that is fine.
func (o *TestOptions) startDatabases(ctx context.Context, b env.Bench, w io.Writer) (func(), error) {
	sb := services.Bench{Root: b.Project.Root, Dir: b.Dir}
	up, err := services.Answers(ctx, sb)
	if err != nil {
		return nil, err
	}
	if up {
		if err = env.WaitDB(ctx, o.Runner, b); err != nil {
			return nil, err
		}
		return func() {}, nil
	}
	notef(w, "Starting MariaDB and Redis for the test run; they stop when it ends\n")
	stop := func() {
		_, serr := services.Stop(context.WithoutCancel(ctx), o.Runner, sb, services.StopOptions{Progress: w})
		if serr != nil {
			notef(w, "MariaDB and Redis did not stop: %v; weg stop stops them\n", serr)
			return
		}
		notef(w, "Stopped MariaDB and Redis\n")
	}
	spec := services.Spec(b.Project.Root, b.Dir, b.Config)
	_, err = services.Start(ctx, o.Runner, sb, spec, services.StartOptions{
		Only: services.DatabaseServices(), Progress: w, Getenv: o.Getenv,
	})
	if err != nil {
		// A launcher that came up before the failure is this run's own.
		if launched, aerr := services.Answers(context.WithoutCancel(ctx), sb); aerr == nil && launched {
			stop()
		}
		return nil, err
	}
	if err = env.WaitDB(ctx, o.Runner, b); err != nil {
		stop()
		return nil, err
	}
	return stop, nil
}
