package env

import (
	"context"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/run"
)

// ApplyOptions tunes Apply.
type ApplyOptions struct {
	// Progress receives a line per step and the output of every tool a
	// step runs; nil discards both. A command passes its stderr, so
	// stdout carries data only.
	Progress io.Writer
	// CacheDir is where the Frappe helper is installed; empty means the
	// user cache directory.
	CacheDir string
	// Getenv reads the variables the services' socket fallback uses; nil
	// means os.Getenv.
	Getenv func(string) string
	// Now is the clock a backup's directory is named by; nil means
	// time.Now.
	Now func() time.Time
}

// stepFunc carries out one step. Each one is idempotent: run again after
// it completed, or after it failed part way, it ends where one clean run
// would. A step that creates something weg owns ends with done.
type stepFunc func(*applier, Step) error

// stepFuncs maps every kind to the function that carries it out.
var stepFuncs = map[Kind]stepFunc{
	KindLayout:        (*applier).layout,
	KindDevbox:        (*applier).devbox,
	KindServiceConfig: (*applier).serviceConfig,
	KindCompose:       (*applier).compose,
	KindCommonConfig:  (*applier).commonConfig,
	KindFetchApp:      (*applier).fetchApp,
	KindSwitchApp:     (*applier).switchApp,
	KindUpdateApp:     (*applier).updateApp,
	KindAppsTxt:       (*applier).appsTxt,
	KindPythonEnv:     (*applier).pythonEnv,
	KindPythonInstall: (*applier).pythonInstall,
	KindNodeInstall:   (*applier).nodeInstall,
	KindBuild:         (*applier).build,
	KindStartDB:       (*applier).startDB,
	KindMigrate:       (*applier).migrate,
	KindNewSite:       (*applier).newSite,
	KindSiteConfig:    (*applier).siteConfig,
	KindInstallApps:   (*applier).installApps,
	// The version change's own steps never reach Apply.
	KindStopAppServices:  (*applier).versionChangeOnly,
	KindBackup:           (*applier).versionChangeOnly,
	KindSwitch:           (*applier).versionChangeOnly,
	KindNode:             (*applier).versionChangeOnly,
	KindCheckServices:    (*applier).versionChangeOnly,
	KindStart:            (*applier).versionChangeOnly,
	KindSwitchBack:       (*applier).versionChangeOnly,
	KindRemoveFlowServer: (*applier).versionChangeOnly,
	KindAwaitRestore:     (*applier).versionChangeOnly,
}

// applier carries one Apply.
type applier struct {
	ctx  context.Context
	r    run.Runner
	b    Bench
	opts ApplyOptions
	// record is what the running step created, set by done.
	record func(*state.State)
}

// Apply carries out the steps of plan p on bench b in order, through r.
// After each step it records in .weg/state.json what the step created, so
// the state only ever holds completed steps and a run that stops part way
// resumes where it stopped. A [[sites]] config key that new-site owns is
// refused before anything runs, and so is a plan that changes the Frappe
// version, which only the version change applies. When ctx is cancelled
// the running tool's group is stopped and Apply returns the context's
// error.
func Apply(ctx context.Context, r run.Runner, b Bench, p Plan, opts ApplyOptions) error {
	if err := checkSiteConfigs(b); err != nil {
		return err
	}
	if vc := p.VersionChange; vc != nil {
		return errs.Refused(errs.CodeUnsupportedVersion, fmt.Sprintf(
			"the bench was built for Frappe v%s and weg.toml asks for v%s; sync applies that only as a version change",
			vc.From, vc.To)).WithHint("weg sync --allow-version-change")
	}
	a := &applier{ctx: ctx, r: r, b: b, opts: opts}
	for _, s := range p.Steps {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("sync stopped before %s; run it again to continue: %w", stepName(s), err)
		}
		if err := a.step(s); err != nil {
			return err
		}
	}
	return nil
}

// step carries out s and records what it created.
func (a *applier) step(s Step) error {
	fn, ok := stepFuncs[s.Kind]
	if !ok {
		return errs.Failure(errs.CodeFailure, "the plan holds an unknown step "+s.ID, nil)
	}
	progressf(a.opts.Progress, "==> %s\n", stepName(s))
	a.record = nil
	err := fn(a, s)
	if cerr := a.ctx.Err(); err != nil && cerr != nil {
		return fmt.Errorf("sync stopped during %s; run it again to continue: %w", stepName(s), cerr)
	}
	if err != nil || a.record == nil {
		return err
	}
	return state.Update(a.b.Project.Root, func(st *state.State) error { a.record(st); return nil })
}

// done notes what the running step created. Apply records it once the
// step has returned without error.
func (a *applier) done(record func(*state.State)) error {
	a.record = record
	return nil
}

// run runs c through the runner with its output on Progress.
func (a *applier) run(c run.Cmd) error {
	c.Stdout, c.Stderr = a.opts.Progress, a.opts.Progress
	return a.r.Run(a.ctx, c)
}

// envRun runs argv in cwd inside the bench's environment: through devbox
// when the bench has a devbox.json by now, directly otherwise.
func (a *applier) envRun(what string, argv []string, cwd string) error {
	c, err := frappe.EnvCommand(a.opts.CacheDir, frappe.BenchAt(a.b.Dir), argv, cwd, nil)
	if err != nil {
		return err
	}
	if err = a.run(c); err != nil {
		return errs.Failure(errs.CodeFailure, what, err)
	}
	return nil
}

// bench runs a bench_helper command in the bench.
func (a *applier) bench(what string, args []string) error {
	c, err := frappe.BenchCommand(a.opts.CacheDir, a.b.Dir, args)
	if err != nil {
		return err
	}
	if err = a.run(c); err != nil {
		return errs.Failure(errs.CodeFailure, what, err)
	}
	return nil
}

// addName returns list with name appended unless it is there already.
func addName(list []string, name string) []string {
	if slices.Contains(list, name) {
		return list
	}
	return append(list, name)
}

// envOf returns st's environment record, creating it.
func envOf(st *state.State) *state.Env {
	if st.Env == nil {
		st.Env = &state.Env{}
	}
	return st.Env
}

// setCommit records commit for app in *m, creating the map.
func setCommit(m *map[string]string, app, commit string) {
	if *m == nil {
		*m = map[string]string{}
	}
	(*m)[app] = commit
}

func progressf(w io.Writer, format string, args ...any) {
	if w != nil {
		_, _ = fmt.Fprintf(w, format, args...)
	}
}
