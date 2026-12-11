package project

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/project"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/scaffold"
	"github.com/gavindsouza/weg/internal/toolchain"
)

// InitOptions holds what init runs with.
type InitOptions struct {
	setup

	// Dir is the argument: the directory to adopt, "." when none is given.
	Dir    string
	Bench  bool
	App    bool
	Frappe int
	Site   string
	NoSync bool
	Yes    bool
	Output result.Options

	// given names the flags set on the command line.
	given map[string]bool
}

// How init adopted a directory, as InitResult.Adopted names it.
const (
	AdoptedApp       = "app"
	AdoptedBench     = "bench"
	AdoptedOldLayout = "old_layout"
	AdoptedExisting  = "existing"
)

// InitResult is what init prints under --json.
type InitResult struct {
	Path    string         `json:"path"`
	Layout  project.Layout `json:"layout"`
	Adopted string         `json:"adopted"`
	Frappe  int            `json:"frappe"`
	Synced  bool           `json:"synced"`
	// MovedTo is where an older weg's .weg went: .weg/old.
	MovedTo string `json:"moved_to,omitempty"`
	// LegacyState is where the legacy engine's state.json went.
	LegacyState string `json:"legacy_state,omitempty"`
}

const initHelp = `Adopt an existing app repository or bench and build its environment.

init looks at <dir> (default the current directory) and adopts what it
finds, in this order:

  an older weg's bench   .weg/ holds weg.toml, apps/, sites/ or devbox.json
                         directly. init moves .weg to .weg/old, keeping
                         everything in it, then adopts the app as below.
  a weg project          weg.toml, or [tool.weg] in pyproject.toml. init
                         says it is already initialised and syncs it. A
                         .weg/state.json the legacy engine wrote is moved to
                         .weg/state.legacy.json first.
  an app repository      pyproject.toml and a module with hooks.py. init
                         writes [tool.weg] into pyproject.toml and adds the
                         anchored /.weg/ lines to .gitignore. A [tool.weg]
                         an older weg wrote is replaced only after init
                         shows the diff and you agree, or with --yes.
  a bench                apps/ and sites/. init writes weg.toml naming the
                         bench's apps and sites, and adds its lines to
                         .gitignore.

The app's Frappe major is --frappe, else [tool.weg.dev] frappe from an
older weg, else the newest version the CI workflows name, else the answer
on a terminal, else the newest supported. A bench's is that of
apps/frappe unless --frappe says otherwise.

init then does what weg sync does, with every step on stderr. It needs
Nix, devbox and uv, and checks them before writing anything, as weg new
does: devbox and uv weg installs into its own tool directory after asking,
or under --yes; Nix it never installs.

Flags:
  --app            adopt <dir> as an app repository
  --bench          adopt <dir> as a bench
  --frappe N       the Frappe major the project runs: {versions}
  --site NAME      the dev site: an app's defaults to <module>.localhost; a
                   bench's becomes its default site, added when missing
  --no-sync        write the config and build nothing; run weg sync later
  -y, --yes        move an older weg's .weg, replace [tool.weg] and install
                   devbox and uv without asking
  --json           print {"path", "layout", "adopted", "frappe", "synced",
                   "moved_to", "legacy_state"}
  --jq EXPR        filter that JSON with a jq expression (implies --json)

Without --json, init prints nothing on stdout.

Exit codes:
  0    the directory was adopted (and built, unless --no-sync)
  1    a step failed; what was written so far stays
  2    nothing to adopt, or a bad version, flag or directory
  3    a move or replace was not agreed to, or a tool is missing and weg
       may not install it; nothing was changed
  130  interrupted

Examples:
  weg init
  weg init ../my-app --frappe {oldest} --yes
  weg init ~/frappe-bench --bench --no-sync --json`

func initLong() string {
	supported := compat.Supported()
	return strings.NewReplacer(
		"{versions}", joinInts(supported, " or "),
		"{oldest}", strconv.Itoa(slices.Min(supported)),
	).Replace(initHelp)
}

// NewCmdInit returns the init command. runF replaces the run, for tests of
// the flags; nil adopts the directory.
func NewCmdInit(f *cmdutil.Factory, runF func(*InitOptions) error) *cobra.Command {
	opts := &InitOptions{setup: newSetup(f)}
	cmd := &cobra.Command{
		Use:   "init [dir]",
		Short: "Adopt an existing app repository or bench and build its environment",
		Long:  initLong(),
		Args:  cmdutil.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Dir = "."
			if len(args) == 1 {
				opts.Dir = args[0]
			}
			opts.given = map[string]bool{}
			cmd.Flags().Visit(func(fl *pflag.Flag) { opts.given[fl.Name] = true })
			if runF != nil {
				return runF(opts)
			}
			return runInitCmd(cmd, opts)
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&opts.App, "app", false, "Adopt the directory as an app repository")
	fl.BoolVar(&opts.Bench, "bench", false, "Adopt the directory as a bench")
	fl.IntVar(&opts.Frappe, "frappe", 0, "Frappe major (default from the project)")
	fl.StringVar(&opts.Site, "site", "", "Dev site name")
	fl.BoolVar(&opts.NoSync, "no-sync", false, "Write the config only; build nothing")
	fl.BoolVarP(&opts.Yes, "yes", "y", false, "Move, replace and install without asking")
	fl.BoolVar(&opts.Output.JSON, "json", false, "Print the result as JSON")
	fl.StringVar(&opts.Output.JQ, "jq", "", "Filter the JSON result with a jq expression (implies --json)")
	cmd.MarkFlagsMutuallyExclusive("app", "bench")
	return cmd
}

func runInitCmd(cmd *cobra.Command, o *InitOptions) error {
	return report(cmd, o.IO, o.Output, func(ctx context.Context) (InitResult, error) { return runInit(ctx, o) })
}

// adoption is what init found and will write, settled before anything is.
type adoption struct {
	result InitResult
	// write makes the change; nil when there is none.
	write func() error
	// done is the note printed after write.
	done string
}

func runInit(ctx context.Context, o *InitOptions) (InitResult, error) {
	dir, err := o.validate()
	if err != nil {
		return InitResult{}, err
	}
	a, err := o.adopt(ctx, dir)
	if err != nil {
		return InitResult{}, err
	}
	// An older weg's state.json moves to .weg/old with the rest of its .weg.
	legacyState := false
	if a.result.Adopted != AdoptedOldLayout {
		if legacyState, err = hasLegacyState(dir); err != nil {
			return InitResult{}, err
		}
	}
	var missing []toolchain.Tool
	if !o.NoSync {
		if missing, err = o.checkTools(ctx, o.Yes); err != nil {
			return InitResult{}, err
		}
	}
	if err = o.apply(&a, dir, legacyState); err != nil || o.NoSync {
		return a.result, err
	}
	if err = o.build(ctx, dir, missing); err != nil {
		return a.result, err
	}
	a.result.Synced = true
	return a.result, nil
}

// apply writes what adopt settled and sets aside a legacy state file.
func (o *InitOptions) apply(a *adoption, dir string, legacyState bool) error {
	w := progress(o.IO, o.Chatter)
	if a.write != nil {
		if err := a.write(); err != nil {
			return err
		}
	}
	notef(w, "%s\n", a.done)
	if legacyState {
		to, err := setAsideLegacyState(dir)
		if err != nil {
			return err
		}
		a.result.LegacyState = to
		notef(w, "Moved the legacy engine's .weg/state.json to %s; the next sync records the bench again\n", to)
	}
	if o.NoSync {
		notef(w, "Run weg sync in %s to build its environment\n", dir)
	}
	return nil
}

// validate checks the flags and returns the directory to adopt, absolute
// with its symlinks resolved.
func (o *InitOptions) validate() (string, error) {
	if o.given["frappe"] {
		if _, err := compat.Resolve(strconv.Itoa(o.Frappe)); err != nil {
			return "", err
		}
	}
	if o.given["site"] && o.Site == "" {
		return "", errs.Usage(errs.CodeUsage, "the site needs a name")
	}
	abs, err := filepath.Abs(o.Dir)
	if err != nil {
		return "", errs.Failure(errs.CodeFailure, "find the directory "+o.Dir, err)
	}
	info, err := os.Stat(abs)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", errs.Usage(errs.CodeUsage, o.Dir+" does not exist; create a project with weg new")
	case err != nil:
		return "", errs.Failure(errs.CodeFailure, "check "+o.Dir, err)
	case !info.IsDir():
		return "", errs.Usage(errs.CodeUsage, o.Dir+" is not a directory")
	}
	dir, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", errs.Failure(errs.CodeFailure, "resolve "+o.Dir, err)
	}
	return dir, nil
}

// adopt decides how dir is adopted and asks every question, writing
// nothing.
func (o *InitOptions) adopt(ctx context.Context, dir string) (adoption, error) {
	old, err := project.OldLayout(dir)
	if err != nil {
		return adoption{}, err
	}
	resume, err := exists(filepath.Join(dir, ".weg-old"))
	if err != nil {
		return adoption{}, err
	}
	if old || resume {
		return o.adoptOldLayout(dir, resume)
	}
	p, ok, err := existingProject(dir)
	if err != nil {
		return adoption{}, err
	}
	if ok {
		return o.adoptExisting(dir, p)
	}
	return o.adoptNew(ctx, dir)
}

// adoptNew adopts an app repository or a bench weg has not set up.
func (o *InitOptions) adoptNew(ctx context.Context, dir string) (adoption, error) {
	facts, app, err := o.detectApp(dir)
	if err != nil {
		return adoption{}, err
	}
	if app {
		return o.adoptApp(dir, facts)
	}
	bench := o.Bench
	if !bench {
		if bench, err = isBench(dir); err != nil {
			return adoption{}, err
		}
	}
	if bench {
		return o.adoptBench(ctx, dir)
	}
	return adoption{}, errs.Usage(errs.CodeUsage, "nothing to adopt in "+dir+"; create a project with weg new")
}

// detectApp reads the app repository at dir, and reports whether init
// adopts it as one: under --app, or when it has a module with hooks.py.
func (o *InitOptions) detectApp(dir string) (scaffold.AppFacts, bool, error) {
	if o.Bench {
		return scaffold.AppFacts{}, false, nil
	}
	if !o.App {
		ok, err := exists(filepath.Join(dir, "pyproject.toml"))
		if err != nil || !ok {
			return scaffold.AppFacts{}, false, err
		}
	}
	facts, err := scaffold.DetectApp(dir)
	if err != nil {
		return scaffold.AppFacts{}, false, err
	}
	return facts, o.App || facts.Module != "", nil
}

// adoptOldLayout moves an older weg's .weg to .weg/old and adopts the app.
// resume is set when .weg-old is left from a move that stopped part way.
func (o *InitOptions) adoptOldLayout(dir string, resume bool) (adoption, error) {
	m := oldMove{weg: filepath.Join(dir, ".weg"), aside: filepath.Join(dir, ".weg-old"), resume: resume}
	m.target = filepath.Join(m.weg, "old")
	if err := o.checkOldMove(m); err != nil {
		return adoption{}, err
	}
	facts, err := scaffold.DetectApp(dir)
	if err != nil {
		return adoption{}, err
	}
	a, err := o.adoptApp(dir, facts)
	if err != nil {
		return adoption{}, err
	}
	writeApp := a.write
	a.write = func() error {
		if err := m.run(); err != nil {
			return err
		}
		return writeApp()
	}
	a.result.Adopted, a.result.MovedTo = AdoptedOldLayout, m.target
	a.done = "Moved the older weg's files to " + m.target + "\n" + a.done
	return a, nil
}

// oldMove moves an older weg's .weg to .weg/old through .weg-old: rename
// .weg to .weg-old, create .weg, rename .weg-old to .weg/old. A resumed
// move starts at the second step.
type oldMove struct {
	weg, aside, target string
	resume             bool
}

func (m oldMove) run() error {
	if !m.resume {
		if err := fsutil.Rename(m.weg, m.aside); err != nil {
			return errs.Failure(errs.CodeFailure, "move the older weg's .weg aside", err)
		}
	}
	if err := fsutil.MkdirAll(m.weg); err != nil {
		return errs.Failure(errs.CodeFailure, "create .weg", err)
	}
	if err := fsutil.Rename(m.aside, m.target); err != nil {
		return errs.Failure(errs.CodeFailure, "move the older weg's files to .weg/old", err)
	}
	return nil
}

// checkOldMove refuses a move whose target exists or that --bench
// contradicts, and asks for it unless --yes.
func (o *InitOptions) checkOldMove(m oldMove) error {
	if ok, err := exists(m.target); err != nil || ok {
		if err == nil {
			err = errs.Usage(errs.CodeOldLayout,
				m.target+" already exists, so init cannot move the older weg's files there; "+
					"move "+m.target+" out of the project and run weg init again")
		}
		return err
	}
	if o.Bench {
		return errs.Usage(errs.CodeUsage, "the older weg kept an app's bench in .weg; --bench does not go with it")
	}
	if o.Yes {
		return nil
	}
	question := "Move the older weg's " + m.weg + " to " + m.target + " and build a new bench in .weg/bench?"
	if m.resume {
		question = "Finish moving " + m.aside + " to " + m.target + " and build a new bench in .weg/bench?"
	}
	ok, err := o.IO.Confirm(question, true, "yes")
	if err != nil {
		return err
	}
	if !ok {
		return errs.Refused(errs.CodeNeedsConfirmation,
			"nothing was changed; run weg init again with --yes to move the older weg's .weg to "+m.target)
	}
	return nil
}

// existingProject returns the weg project rooted at dir, if there is one.
// An app whose [tool.weg] an older weg wrote is not one: it is adopted
// again.
func existingProject(dir string) (project.Project, bool, error) {
	p, err := project.Find(dir)
	var e *errs.Error
	if errors.As(err, &e) && e.Code == errs.CodeNoProject {
		return project.Project{}, false, nil
	}
	if err != nil || p.Root != dir {
		return project.Project{}, false, err
	}
	if p.Layout == project.App {
		facts, err := scaffold.DetectApp(dir)
		if err != nil {
			return project.Project{}, false, err
		}
		if legacyToolWeg(facts) {
			return project.Project{}, false, nil
		}
	}
	return p, true, nil
}

// legacyToolWeg reports whether the app's [tool.weg] holds what an older
// weg wrote.
func legacyToolWeg(f scaffold.AppFacts) bool {
	l := f.Legacy
	return len(l.CompatibilityFrappe) > 0 || len(l.CompatibilityDatabases) > 0 || l.DevFrappe != "" ||
		l.DevDatabase != ""
}

// adoptExisting syncs a project weg already set up, after setting aside a
// state file the legacy engine wrote.
func (o *InitOptions) adoptExisting(dir string, p project.Project) (adoption, error) {
	rel := filepath.Base(p.Config)
	for _, name := range []string{"frappe", "site"} {
		if o.given[name] {
			return adoption{}, errs.Usage(errs.CodeUsage,
				dir+" is already a weg project and --"+name+" only applies when init writes its config; edit "+rel)
		}
	}
	if (o.Bench && p.Layout != project.Bench) || (o.App && p.Layout != project.App) {
		return adoption{}, errs.Usage(errs.CodeUsage, dir+" is already a weg project with the "+p.Layout.String()+" layout")
	}
	b, err := env.Open(dir)
	if err != nil {
		return adoption{}, err
	}
	return adoption{
		result: InitResult{Path: dir, Layout: p.Layout, Adopted: AdoptedExisting, Frappe: b.Profile.Major},
		done:   dir + " is already initialised as a " + p.Layout.String() + " project (" + rel + ")",
	}, nil
}

// hasLegacyState reports whether dir's .weg/state.json is the legacy
// engine's, and refuses when the file it would be moved to exists.
func hasLegacyState(dir string) (bool, error) {
	_, err := state.Load(dir)
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeLegacyState {
		// Any other problem with the file is the reconcile's to report.
		return false, nil
	}
	to := filepath.Join(dir, ".weg", "state.legacy.json")
	if ok, err := exists(to); err != nil || ok {
		if err == nil {
			err = errs.Usage(errs.CodeLegacyState,
				".weg/state.json was written by the legacy engine and "+to+" already exists; "+
					"move one of them out of .weg and run weg init again")
		}
		return false, err
	}
	return true, nil
}

// setAsideLegacyState moves the legacy engine's .weg/state.json to
// .weg/state.legacy.json and returns that path.
func setAsideLegacyState(dir string) (string, error) {
	to := filepath.Join(dir, ".weg", "state.legacy.json")
	if err := fsutil.Rename(filepath.Join(dir, ".weg", "state.json"), to); err != nil {
		return "", errs.Failure(errs.CodeFailure, "move the legacy .weg/state.json aside", err)
	}
	return to, nil
}

// adoptApp writes [tool.weg] into the app's pyproject.toml and adds the
// anchored ignore lines to its .gitignore.
func (o *InitOptions) adoptApp(dir string, facts scaffold.AppFacts) (adoption, error) {
	if facts.Module == "" {
		return adoption{}, errs.Usage(errs.CodeUsage,
			dir+" has no module with a hooks.py, so it is not a Frappe app init can adopt")
	}
	major, err := o.appFrappe(facts)
	if err != nil {
		return adoption{}, err
	}
	name := facts.Name
	if name == "" {
		name = facts.Module
	}
	block, err := scaffold.ToolWeg(scaffold.AppData{Name: name, Module: facts.Module, Frappe: major, Site: o.Site})
	if err != nil {
		return adoption{}, err
	}
	py, err := readPyproject(dir)
	if err != nil {
		return adoption{}, err
	}
	updated, err := wegtoml.ReplaceToolWeg(py.src, block)
	if err != nil {
		return adoption{}, err
	}
	done, err := o.settleToolWeg(facts.HasToolWeg, py.src, updated)
	if err != nil {
		return adoption{}, err
	}
	ignore, err := scaffold.AppIgnore()
	if err != nil {
		return adoption{}, err
	}
	return adoption{
		result: InitResult{Path: dir, Layout: project.App, Adopted: AdoptedApp, Frappe: major},
		write: func() error {
			if !bytes.Equal(updated, py.src) {
				if err := fsutil.AtomicWrite(py.path, updated, py.perm); err != nil {
					return errs.Failure(errs.CodeFailure, "write pyproject.toml", err)
				}
			}
			return appendIgnores(dir, ignore)
		},
		done: done,
	}, nil
}

// pyprojectFile is an app's pyproject.toml as init found it.
type pyprojectFile struct {
	path string
	src  []byte
	perm fs.FileMode
}

func readPyproject(dir string) (pyprojectFile, error) {
	path := filepath.Join(dir, "pyproject.toml")
	info, err := os.Stat(path)
	if err != nil {
		return pyprojectFile{}, errs.Failure(errs.CodeConfig, "check pyproject.toml", err)
	}
	src, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return pyprojectFile{}, errs.Failure(errs.CodeConfig, "read pyproject.toml", err)
	}
	return pyprojectFile{path: path, src: src, perm: info.Mode().Perm()}, nil
}

// settleToolWeg returns the note for writing updated over src. When src
// had a [tool.weg] that updated changes, it first shows the diff and asks.
func (o *InitOptions) settleToolWeg(had bool, src, updated []byte) (string, error) {
	switch {
	case bytes.Equal(updated, src):
		return "pyproject.toml already has this [tool.weg]", nil
	case !had:
		return "Added [tool.weg] to pyproject.toml", nil
	}
	return "Replaced [tool.weg] in pyproject.toml", o.confirmReplace(src, updated)
}

// confirmReplace shows the diff from src to updated on stderr and asks to
// replace [tool.weg], unless --yes. Off a terminal without --yes it
// refuses.
func (o *InitOptions) confirmReplace(src, updated []byte) error {
	w := o.IO.ErrOut
	if o.Yes {
		w = progress(o.IO, o.Chatter)
	}
	notef(w, "pyproject.toml already has a [tool.weg], and the new one differs:\n"+
		"--- pyproject.toml\n+++ pyproject.toml\n%s", scaffold.Diff(src, updated))
	if o.Yes {
		return nil
	}
	ok, err := o.IO.Confirm("Replace [tool.weg] in pyproject.toml?", false, "yes")
	if err != nil {
		return err
	}
	if !ok {
		return errs.Refused(errs.CodeNeedsConfirmation,
			"pyproject.toml is unchanged; run weg init again with --yes to replace its [tool.weg]")
	}
	return nil
}

// appFrappe returns the Frappe major an adopted app runs: --frappe, else
// the older weg's [tool.weg.dev] frappe, else the newest major the CI
// workflows name, else the answer on a terminal, else the newest
// supported.
func (o *InitOptions) appFrappe(facts scaffold.AppFacts) (int, error) {
	if o.given["frappe"] {
		return o.Frappe, nil
	}
	if v := facts.Legacy.DevFrappe; v != "" {
		major, err := compat.ParseMajor(v)
		if err == nil {
			if _, err = compat.Lookup(major); err == nil {
				return major, nil
			}
		}
		notef(progress(o.IO, o.Chatter), "pyproject.toml's [tool.weg.dev] names Frappe %s, which this weg does not run\n", v)
	}
	if len(facts.CIVersions) > 0 {
		return slices.Max(facts.CIVersions), nil
	}
	return askFrappe(o.IO, o.IO.CanPrompt() && !o.Yes)
}

// adoptBench writes weg.toml for the bench at dir.
func (o *InitOptions) adoptBench(ctx context.Context, dir string) (adoption, error) {
	facts, err := scaffold.DetectBench(ctx, o.Runner, dir)
	if err != nil {
		return adoption{}, err
	}
	major := facts.Frappe
	if o.given["frappe"] {
		major = o.Frappe
	}
	d, err := scaffold.BenchDataFrom(facts, major)
	if err != nil {
		return adoption{}, err
	}
	if o.given["site"] {
		d.Sites = defaultSite(d.Sites, o.Site)
	}
	files, err := scaffold.Bench(d)
	if err != nil {
		return adoption{}, err
	}
	var config []scaffold.File
	var ignore []byte
	for _, f := range files {
		if f.Path == ".gitignore" {
			ignore = f.Data
		} else {
			config = append(config, f)
		}
	}
	return adoption{
		result: InitResult{Path: dir, Layout: project.Bench, Adopted: AdoptedBench, Frappe: major},
		write: func() error {
			if err := scaffold.Write(dir, config); err != nil {
				return err
			}
			return appendIgnores(dir, ignore)
		},
		done: "Wrote weg.toml for the bench in " + dir,
	}, nil
}

// defaultSite makes name the default site, adding it when the bench has no
// site by that name.
func defaultSite(sites []scaffold.BenchSite, name string) []scaffold.BenchSite {
	found := false
	for i := range sites {
		sites[i].Default = sites[i].Name == name
		found = found || sites[i].Default
	}
	if !found {
		sites = append(sites, scaffold.BenchSite{Name: name, Default: true})
	}
	return sites
}

// appendIgnores appends to dir's .gitignore the anchored lines of rendered,
// those starting with /, that it lacks, creating the file when there is
// none.
func appendIgnores(dir string, rendered []byte) error {
	path := filepath.Join(dir, ".gitignore")
	have, err := os.ReadFile(filepath.Clean(path))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errs.Failure(errs.CodeFailure, "read .gitignore", err)
	}
	present := map[string]bool{}
	for line := range strings.Lines(string(have)) {
		present[strings.TrimSpace(line)] = true
	}
	var add bytes.Buffer
	if len(have) > 0 && !bytes.HasSuffix(have, []byte("\n")) {
		add.WriteByte('\n')
	}
	start := add.Len()
	for line := range strings.Lines(string(rendered)) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "/") && !present[line] {
			present[line] = true
			add.WriteString(line + "\n")
		}
	}
	if add.Len() == start {
		return nil
	}
	if err := fsutil.AppendSync(path, add.Bytes(), 0o644); err != nil {
		return errs.Failure(errs.CodeFailure, "update .gitignore", err)
	}
	return nil
}

// isBench reports whether dir has apps/ and sites/ directories.
func isBench(dir string) (bool, error) {
	for _, name := range []string{"apps", "sites"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, errs.Failure(errs.CodeFailure, "check "+name, err)
		}
		if !info.IsDir() {
			return false, nil
		}
	}
	return true, nil
}

// exists reports whether path names anything, without following a
// symlink.
func exists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, errs.Failure(errs.CodeFailure, "check "+path, err)
	}
	return true, nil
}
