package env

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/pyproject"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
)

// frappeURL is where frappe is cloned from when weg.toml names no url.
const frappeURL = "https://github.com/frappe/frappe"

// uvOverrides pins transitive dependencies an app gets wrong, when the
// bench has one; it is passed to every uv pip install.
const uvOverrides = "uv-overrides.txt"

// fetchApp clones an app on its branch, or links a path app.
func (a *applier) fetchApp(s Step) error {
	app := s.Target
	if target := a.b.linkTarget(app); target != "" {
		if err := a.link(app, target); err != nil {
			return err
		}
	} else if !exists(filepath.Join(a.b.appDir(app), ".git")) {
		if err := a.clone(app, s.Ref); err != nil {
			return err
		}
	}
	return a.done(func(st *state.State) { st.Apps = addName(st.Apps, app) })
}

// link points apps/<app> at the path app's directory.
func (a *applier) link(app, target string) error {
	if !isDir(target) {
		return errs.Usage(errs.CodeConfig, "apps."+app+".path: "+target+" is not a directory")
	}
	dir := a.b.appDir(app)
	if have, err := os.Readlink(dir); err == nil && have == target {
		return nil
	}
	if err := fsutil.Symlink(target, dir); err != nil {
		return errs.Failure(errs.CodeFailure, "link apps/"+app+" to "+target, err)
	}
	return nil
}

// clone makes a shallow, single-branch clone of app at apps/<app>.
func (a *applier) clone(app, branch string) error {
	url := a.b.Config.Apps[app].URL
	if url == "" && app == frappeApp {
		url = frappeURL
	}
	if url == "" {
		return errs.Usage(errs.CodeConfig, "apps."+app+" has neither url nor path")
	}
	args := []string{"clone", "--depth", "1"}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	args = append(args, "--single-branch", url, filepath.Join("apps", app))
	if err := a.run(run.Cmd{Name: "git", Args: args, Dir: a.b.Dir}); err != nil {
		return errs.Failure(errs.CodeGit, "clone "+app+" from "+url, err)
	}
	return nil
}

// switchApp moves a clean checkout to the branch weg.toml names. It never
// runs bench switch-to-branch (ADR 0014): it fetches the one branch into a
// shallow clone and switches to it. A ref that origin has only as a tag is
// fetched as that tag and checked out detached, as clone --branch does.
func (a *applier) switchApp(s Step) error {
	if err := a.refuseDirty(s.Target); err != nil {
		return err
	}
	tag, err := a.remoteTag(s.Target, s.Ref)
	if err != nil {
		return err
	}
	if tag {
		ref := "refs/tags/" + s.Ref
		return a.gitSteps(s.Target,
			[]string{"fetch", "--depth", "1", "origin", "+" + ref + ":" + ref},
			[]string{"switch", "--detach", ref},
		)
	}
	return a.gitSteps(s.Target,
		[]string{"remote", "set-branches", "--add", "origin", s.Ref},
		[]string{"fetch", "--depth", "1", "origin", s.Ref},
		[]string{"switch", "-C", s.Ref, "--track", "origin/" + s.Ref},
	)
}

// remoteTag reports whether origin has ref as a tag and not as a branch.
// A branch wins, as it does for clone --branch.
func (a *applier) remoteTag(app, ref string) (bool, error) {
	out, err := gitOutput(a.ctx, a.r, a.b, app, "ls-remote", "origin", "refs/heads/"+ref, "refs/tags/"+ref)
	if err != nil {
		return false, err
	}
	tag := false
	for line := range strings.SplitSeq(out, "\n") {
		switch _, name, _ := strings.Cut(line, "\t"); name {
		case "refs/heads/" + ref:
			return false, nil
		case "refs/tags/" + ref:
			tag = true
		}
	}
	return tag, nil
}

// updateApp moves a clean checkout to the commit its branch's fetch
// brought: a fast-forward, or on a shallow clone whose HEAD holds no local
// commit, a reset that keeps the working tree's changes.
func (a *applier) updateApp(s Step) error {
	app := s.Target
	if err := a.refuseDirty(app); err != nil {
		return err
	}
	if err := a.gitSteps(app, []string{"fetch", "--depth", "1", "origin", fetchRef(s.Ref)}); err != nil {
		return err
	}
	ffErr := a.gitSteps(app, []string{"merge", "--ff-only", "FETCH_HEAD"})
	if ffErr == nil {
		return nil
	}
	shallow, err := gitOutput(a.ctx, a.r, a.b, app, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return err
	}
	count, err := gitOutput(a.ctx, a.r, a.b, app, "rev-list", "--count", "HEAD")
	if err != nil {
		return err
	}
	if shallow != "true" || count != "1" {
		return errs.Refused(errs.CodeGit, "apps/"+app+" has commits that are not on origin/"+fetchRef(s.Ref)+
			"; merge or rebase them by hand, then run weg sync --update again")
	}
	return a.gitSteps(app, []string{"reset", "--keep", "FETCH_HEAD"})
}

// refuseDirty refuses a checkout with uncommitted changes.
func (a *applier) refuseDirty(app string) error {
	dirty, err := gitOutput(a.ctx, a.r, a.b, app, "status", "--porcelain")
	if err != nil {
		return err
	}
	if dirty != "" {
		return errs.Refused(errs.CodeUncommittedChanges,
			"apps/"+app+" has uncommitted changes; commit or stash them, then run weg sync again")
	}
	return nil
}

// gitSteps runs each git command in app's checkout, in order.
func (a *applier) gitSteps(app string, cmds ...[]string) error {
	for _, args := range cmds {
		argv := append([]string{"-C", a.b.appDir(app)}, args...)
		if err := a.run(run.Cmd{Name: "git", Args: argv}); err != nil {
			return errs.Failure(errs.CodeGit, "git "+args[0]+" in apps/"+app, err)
		}
	}
	return nil
}

// pythonEnv creates the virtual environment with the profile's Python.
// The packages of any older environment are gone with it.
func (a *applier) pythonEnv(Step) error {
	py := a.b.Profile.Python
	if err := a.createVenv(py); err != nil {
		return err
	}
	return a.done(func(st *state.State) {
		env := envOf(st)
		env.Python, env.Installed = py, nil
	})
}

// createVenv creates env/ as a virtual environment of Python py. uv runs
// behind the bench's wrapper and not through the Frappe helper, which
// needs the env/bin/python this creates. --clear replaces what is there:
// devbox's python plugin makes a plain venv at VENV_DIR, which is env/,
// when a devbox run starts without one, so env/ exists before uv runs.
func (a *applier) createVenv(py string) error {
	argv := slices.Concat(frappe.BenchAt(a.b.Dir).Wrapper,
		[]string{"uv", "venv", filepath.Join(a.b.Dir, "env"), "--python", py, "--seed", "--link-mode=copy", "--clear"})
	if err := a.run(run.Cmd{Name: argv[0], Args: argv[1:], Dir: a.b.Dir}); err != nil {
		return errs.Failure(errs.CodeFailure, "create the Python "+py+" environment", err)
	}
	return nil
}

// pythonInstall installs an app's Python package, editable, into env/,
// with the development packages its pyproject.toml lists for bench: a weg
// bench is a dev bench, so it gets what `bench setup requirements --dev`
// adds, resolved together with the app's own pins. An app with no
// pyproject.toml or setup.py has none.
func (a *applier) pythonInstall(s Step) error {
	app := s.Target
	src := a.b.appDir(app)
	if fsutil.FileExists(filepath.Join(src, "pyproject.toml")) || fsutil.FileExists(filepath.Join(src, "setup.py")) {
		dev, err := devDependencies(src)
		if err != nil {
			return err
		}
		argv := slices.Concat([]string{
			"uv", "pip", "install", "--python", filepath.Join("env", "bin", "python"),
			"-e", filepath.Join("apps", app),
		}, dev)
		if fsutil.FileExists(filepath.Join(a.b.Dir, uvOverrides)) {
			argv = append(argv, "--override", uvOverrides)
		}
		if err := a.envRun("install the Python package of "+app, argv, a.b.Dir); err != nil {
			return err
		}
	}
	commit, err := a.commit(app)
	if err != nil {
		return err
	}
	return a.done(func(st *state.State) { setCommit(&envOf(st).Installed, app, commit) })
}

// devDependencies returns the [tool.bench.dev-dependencies] of the app in
// dir as pip specifiers, name then version as bench builds them, sorted.
func devDependencies(dir string) ([]string, error) {
	data, err := os.ReadFile(filepath.Clean(filepath.Join(dir, "pyproject.toml")))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "read "+filepath.Join(dir, "pyproject.toml"), err)
	}
	info, err := pyproject.Decode(data)
	if err != nil {
		return nil, err
	}
	specs := make([]string, 0, len(info.DevDependencies))
	for name, spec := range info.DevDependencies {
		specs = append(specs, name+spec)
	}
	slices.Sort(specs)
	return specs, nil
}

// nodeInstall installs an app's Node packages, when it has a package.json.
func (a *applier) nodeInstall(s Step) error {
	app := s.Target
	if fsutil.FileExists(filepath.Join(a.b.appDir(app), "package.json")) {
		if err := a.envRun("install the Node packages of "+app, []string{"yarn", "install"}, a.b.appDir(app)); err != nil {
			return err
		}
	}
	commit, err := a.commit(app)
	if err != nil {
		return err
	}
	return a.done(func(st *state.State) { setCommit(&envOf(st).NodeInstalled, app, commit) })
}

// build builds every app's assets. A bench with no recorded Frappe major
// gets the profile's: its environment was just built for it.
func (a *applier) build(Step) error {
	if err := a.bench("build the assets", frappe.Build()); err != nil {
		return err
	}
	built := map[string]string{}
	for _, app := range a.b.included() {
		commit, err := a.commit(app)
		if err != nil {
			return err
		}
		built[app] = commit
	}
	major := strconv.Itoa(a.b.Profile.Major)
	return a.done(func(st *state.State) {
		envOf(st).Built = built
		if st.Frappe == "" {
			st.Frappe = major
		}
	})
}

// commit returns app's fingerprint as the probe reads it: its HEAD, or
// "link:<dir>" for a path app outside git.
func (a *applier) commit(app string) (string, error) {
	if target := a.b.linkTarget(app); target != "" && !exists(filepath.Join(a.b.appDir(app), ".git")) {
		return "link:" + target, nil
	}
	return gitOutput(a.ctx, a.r, a.b, app, "rev-parse", "HEAD")
}
