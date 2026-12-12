package project

import (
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
	clienv "github.com/gavindsouza/weg/internal/cli/env"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/project"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/scaffold"
	"github.com/gavindsouza/weg/internal/toolchain"
)

// NewOptions holds what new runs with.
type NewOptions struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Chatter func() cmdutil.Chatter

	// Name is the argument: the directory to create and the app's name.
	Name    string
	Bench   bool
	Frappe  int
	Title   string
	Author  string
	Email   string
	License string
	Site    string
	NoSync  bool
	NoCI    bool
	Yes     bool
	Output  result.Options

	// given names the flags set on the command line, so a flag given its
	// default value is not asked for again.
	given map[string]bool
	// toolEnv is what the toolchain check and install read; setenv puts
	// weg's tool directory on PATH after an install.
	toolEnv toolchain.Env
	setenv  func(string, string) error
}

// NewResult is what new prints under --json.
type NewResult struct {
	Path   string         `json:"path"`
	Layout project.Layout `json:"layout"`
	App    string         `json:"app,omitempty"`
	Frappe int            `json:"frappe"`
	Site   string         `json:"site"`
	Synced bool           `json:"synced"`
}

// appFlags are the flags that only the app layout reads.
var appFlags = []string{"title", "author", "email", "license", "no-ci"}

// newHelp is the long help; {versions}, {newest} and {oldest} stand for the
// supported Frappe majors, filled in from compat by newLong.
const newHelp = `Create a project from nothing and build its environment.

new creates the directory <name> under the current one and writes a new
project into it. By default that is an app: the app's repository is the
project, pyproject.toml carries its weg settings under [tool.weg], and the
bench lives hidden in .weg/bench. --bench writes a bench instead: weg.toml
at the root, with apps/ and sites/ beside it once it is built. A directory
that already exists is used when none of the files new writes are in it.

On a terminal new asks for every value no flag gives, with the default in
brackets; Enter takes it. Off a terminal, or with --yes, it takes the
defaults and asks nothing.

new then does what weg sync does: it prints the plan and builds the bench,
with every step on stderr. The environment needs Nix, devbox and uv. weg
never installs Nix and refuses without it, naming the command that does.
devbox and uv weg installs itself, pinned and checksum-verified, into its
own tool directory; it asks first on a terminal, and off one it refuses
unless --yes is given. Nothing is written before these checks pass.

Flags:
  --bench          write a bench (weg.toml, apps/, sites/) instead of an app
  --frappe N       the Frappe major the project runs: {versions} (default {newest})
  --site NAME      the dev site (default <module>.localhost)
  --title TEXT     the app's title (default from <name>; app only)
  --author NAME    the app's author (default git config user.name; app only)
  --email ADDRESS  the author's email (default git config user.email; app only)
  --license NAME   the app's license (default MIT; app only)
  --no-ci          leave out the GitHub Actions workflow (app only)
  --no-sync        write the files and build nothing; run weg sync later
  -y, --yes        take every default and install devbox and uv unasked
  --json           print {"path", "layout", "app", "frappe", "site", "synced"}
  --jq EXPR        filter that JSON with a jq expression (implies --json)

Without --json, new prints nothing on stdout.

Exit codes:
  0    the project was created (and built, unless --no-sync)
  1    a step failed; the files written so far stay
  2    a bad name, version or flag, or a file new would write exists
  3    a tool is missing and weg may not install it
  130  interrupted

Examples:
  weg new my-app
  weg new my-app --frappe {oldest} --author "Ada Lovelace" --email ada@example.com --yes
  weg new shop-bench --bench --site shop.localhost
  weg new my-app --no-sync --json`

// newLong returns the long help with the supported Frappe majors.
func newLong() string {
	supported := compat.Supported()
	return strings.NewReplacer(
		"{versions}", joinInts(supported, " or "),
		"{newest}", strconv.Itoa(slices.Max(supported)),
		"{oldest}", strconv.Itoa(slices.Min(supported)),
	).Replace(newHelp)
}

// NewCmdNew returns the new command. runF replaces the run, for tests of
// the flags; nil creates the project.
func NewCmdNew(f *cmdutil.Factory, runF func(*NewOptions) error) *cobra.Command {
	toolEnv := toolchain.DefaultEnv()
	if f.Getenv != nil {
		toolEnv.Getenv = f.Getenv
	}
	opts := &NewOptions{
		IO: f.IOStreams, Runner: f.Runner, Chatter: f.Chatter,
		toolEnv: toolEnv, setenv: os.Setenv,
	}
	cmd := &cobra.Command{
		Use:   "new <name>",
		Short: "Create a new app or bench and build its environment",
		Long:  newLong(),
		Args:  cmdutil.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			opts.given = map[string]bool{}
			cmd.Flags().Visit(func(fl *pflag.Flag) { opts.given[fl.Name] = true })
			if runF != nil {
				return runF(opts)
			}
			return runNewCmd(cmd, opts)
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&opts.Bench, "bench", false, "Write a bench with apps/ and sites/ instead of an app")
	fl.IntVar(&opts.Frappe, "frappe", 0, "Frappe major (default the newest supported)")
	fl.StringVar(&opts.Title, "title", "", "App title (default from the name)")
	fl.StringVar(&opts.Author, "author", "", "Author name (default git config user.name)")
	fl.StringVar(&opts.Email, "email", "", "Author email (default git config user.email)")
	fl.StringVar(&opts.License, "license", "MIT", "App license")
	fl.StringVar(&opts.Site, "site", "", "Dev site name (default <module>.localhost)")
	fl.BoolVar(&opts.NoSync, "no-sync", false, "Write the files only; build nothing")
	fl.BoolVar(&opts.NoCI, "no-ci", false, "Leave out the CI workflow (app layout only)")
	fl.BoolVarP(&opts.Yes, "yes", "y", false, "Take every default and install devbox and uv without asking")
	fl.BoolVar(&opts.Output.JSON, "json", false, "Print the result as JSON")
	fl.StringVar(&opts.Output.JQ, "jq", "", "Filter the JSON result with a jq expression (implies --json)")
	return cmd
}

// runNewCmd runs new, prints its result under --json and reports errors in
// the JSON shape when that is asked for.
func runNewCmd(cmd *cobra.Command, o *NewOptions) error {
	asJSON := o.Output.JSON || o.Output.JQ != ""
	ctx, stop := cmdutil.InterruptContext(cmd.Context())
	defer stop()
	res, err := runNew(ctx, o)
	err = cmdutil.Interrupted(ctx, err)
	if err == nil && asJSON {
		err = result.Write(o.IO, res, o.Output)
	}
	return cmdutil.JSONError(cmd, o.IO, asJSON, err)
}

// newPlan is what new writes and builds, settled before anything is.
type newPlan struct {
	dir    string
	result NewResult
	files  []scaffold.File
}

func runNew(ctx context.Context, o *NewOptions) (NewResult, error) {
	p, err := o.plan(ctx)
	if err != nil {
		return NewResult{}, err
	}
	var missing []toolchain.Tool
	if !o.NoSync {
		if missing, err = o.checkTools(ctx); err != nil {
			return NewResult{}, err
		}
	}
	if err = scaffold.Write(p.dir, p.files); err != nil {
		return NewResult{}, err
	}
	w := progress(o.IO, o.Chatter)
	notef(w, "Created %s %s in %s\n", p.result.Layout, o.Name, p.dir)
	if o.NoSync {
		notef(w, "Run weg sync in %s to build its environment\n", o.Name)
		return p.result, nil
	}
	if err = o.installTools(ctx, missing); err != nil {
		return p.result, err
	}
	b, err := env.Open(p.dir)
	if err != nil {
		return p.result, err
	}
	sync := &clienv.SyncOptions{IO: planStreams(o.IO), Runner: o.Runner, Chatter: o.Chatter}
	if err = clienv.Reconcile(ctx, sync, b); err != nil {
		return p.result, err
	}
	p.result.Synced = true
	return p.result, nil
}

// plan validates the arguments, settles every value and renders the
// files, without writing anything.
func (o *NewOptions) plan(ctx context.Context) (newPlan, error) {
	mod, err := o.validate()
	if err != nil {
		return newPlan{}, err
	}
	dir, err := targetDir(o.Name)
	if err != nil {
		return newPlan{}, err
	}
	ask := o.IO.CanPrompt() && !o.Yes
	major, err := o.frappe(ask)
	if err != nil {
		return newPlan{}, err
	}
	site, err := o.value(ask, "site", "Site name", o.Site, strings.ReplaceAll(mod, "_", "-")+".localhost")
	if err != nil {
		return newPlan{}, err
	}
	if site == "" {
		return newPlan{}, errs.Usage(errs.CodeUsage, "the site needs a name")
	}
	res := NewResult{Path: dir, Layout: project.Bench, Frappe: major, Site: site}
	if o.Bench {
		files, berr := scaffold.Bench(scaffold.BenchData{
			Frappe: major, Sites: []scaffold.BenchSite{{Name: site, Default: true}},
		})
		return newPlan{dir: dir, result: res, files: files}, berr
	}
	d, err := o.appData(ctx, ask, mod)
	if err != nil {
		return newPlan{}, err
	}
	d.Frappe, d.Site = major, site
	files, err := scaffold.App(d, !o.NoCI)
	res.Layout, res.App = project.App, mod
	return newPlan{dir: dir, result: res, files: files}, err
}

// validate checks the name, --frappe and the flags only an app reads, and
// returns the app's module.
func (o *NewOptions) validate() (string, error) {
	if o.Name == "." || o.Name == ".." || strings.ContainsAny(o.Name, `/\`) {
		return "", errs.Usage(errs.CodeUsage,
			"the name "+strconv.Quote(o.Name)+" is a path; new takes a name and creates that directory here")
	}
	mod, err := scaffold.Module(o.Name)
	if err != nil {
		return "", err
	}
	if o.given["frappe"] {
		if _, err := compat.Resolve(strconv.Itoa(o.Frappe)); err != nil {
			return "", err
		}
	}
	if o.Bench {
		for _, name := range appFlags {
			if o.given[name] {
				return "", errs.Usage(errs.CodeUsage, "--"+name+" sets up an app and does not go with --bench")
			}
		}
	}
	return mod, nil
}

// targetDir returns the absolute directory new writes into. It may exist,
// as a directory.
func targetDir(name string) (string, error) {
	dir, err := filepath.Abs(name)
	if err != nil {
		return "", errs.Failure(errs.CodeFailure, "find the directory for "+name, err)
	}
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return dir, nil
	case err != nil:
		return "", errs.Failure(errs.CodeFailure, "check "+name, err)
	case !info.IsDir():
		return "", errs.Usage(errs.CodeUsage, name+" exists and is not a directory; nothing was written")
	}
	return dir, nil
}

// frappe returns the Frappe major: the flag, else the answer, else the
// newest supported one.
func (o *NewOptions) frappe(ask bool) (int, error) {
	if o.given["frappe"] {
		return o.Frappe, nil
	}
	supported := compat.Supported()
	newest := strconv.Itoa(slices.Max(supported))
	answer, err := o.value(ask, "frappe", "Frappe version ("+joinInts(supported, ", ")+")", "", newest)
	if err != nil {
		return 0, err
	}
	major, err := compat.ParseMajor(answer)
	if err != nil {
		return 0, err
	}
	if _, err := compat.Lookup(major); err != nil {
		return 0, err
	}
	return major, nil
}

// appData settles the values only an app reads.
func (o *NewOptions) appData(ctx context.Context, ask bool, mod string) (scaffold.AppData, error) {
	d := scaffold.AppData{Name: o.Name, Module: mod}
	fields := []struct {
		flag, question string
		value          string
		def            func() string
		into           *string
	}{
		{"title", "App title", o.Title, func() string { return scaffold.Title(o.Name) }, &d.Title},
		{"author", "Author name", o.Author, func() string { return o.gitConfig(ctx, "user.name") }, &d.Author},
		{"email", "Author email", o.Email, func() string { return o.gitConfig(ctx, "user.email") }, &d.Email},
		{"license", "License", o.License, func() string { return "MIT" }, &d.License},
	}
	for _, f := range fields {
		v, err := o.valueFunc(ask, f.flag, f.question, f.value, f.def)
		if err != nil {
			return scaffold.AppData{}, err
		}
		*f.into = v
	}
	d.Description = d.Title
	return d, nil
}

// value returns the flag's value when it was given, else the answer to
// question on a terminal, else def.
func (o *NewOptions) value(ask bool, flag, question, value, def string) (string, error) {
	return o.valueFunc(ask, flag, question, value, func() string { return def })
}

// valueFunc is value with a default that is only worked out when needed.
func (o *NewOptions) valueFunc(ask bool, flag, question, value string, def func() string) (string, error) {
	if o.given[flag] {
		return value, nil
	}
	if !ask {
		return def(), nil
	}
	v, err := o.IO.Input(question, def(), flag)
	if err != nil {
		return "", err
	}
	return v, nil
}

// gitConfig reads one git setting, or nothing when git has none.
func (o *NewOptions) gitConfig(ctx context.Context, key string) string {
	out, err := o.Runner.Output(ctx, run.Cmd{Name: "git", Args: []string{"config", "--get", key}})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func joinInts(list []int, sep string) string {
	parts := make([]string, len(list))
	for i, v := range list {
		parts[i] = strconv.Itoa(v)
	}
	return strings.Join(parts, sep)
}
