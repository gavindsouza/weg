package env

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// apps: each included app is cloned on its branch, or linked when it has
// a path.
func (p *prober) apps() error {
	for _, app := range p.b.included() {
		var err error
		if target := p.b.linkTarget(app); target != "" {
			err = p.linkedApp(app, target)
		} else {
			err = p.clonedApp(app)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *prober) linkedApp(app, target string) error {
	dir := p.b.appDir(app)
	// A missing link or a directory reads as "", which is never the target.
	if have, _ := os.Readlink(dir); have != target {
		p.moved[app] = true
		p.addRef(KindFetchApp, app, target, "apps/"+app+" is not a link to "+target)
		return nil
	}
	if !exists(filepath.Join(dir, ".git")) {
		p.commits[app] = "link:" + target
		return nil
	}
	commit, err := p.git(app, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	p.commits[app] = commit
	return nil
}

func (p *prober) clonedApp(app string) error {
	want := p.b.branch(app)
	if !exists(filepath.Join(p.b.appDir(app), ".git")) {
		p.moved[app] = true
		p.addRef(KindFetchApp, app, want, "apps/"+app+" is not a git checkout")
		return nil
	}
	tag := false
	if want != "" {
		branch, onTag, err := headOn(p.ctx, p.r, p.b, app, want)
		if err != nil {
			return err
		}
		if branch != want && !onTag {
			return p.switchApp(app, branch, want)
		}
		tag = onTag
	}
	commit, err := p.git(app, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	// A tag does not move, so update has nothing to fetch for it.
	if p.update && !tag {
		return p.upstream(app, want, commit)
	}
	p.commits[app] = commit
	return nil
}

// upstream fetches app's branch, or the remote's HEAD when weg.toml names
// none, and plans update-app when the fetch brought a commit other than
// head.
func (p *prober) upstream(app, branch, head string) error {
	if _, err := p.git(app, "fetch", "--depth", "1", "origin", fetchRef(branch)); err != nil {
		return err
	}
	fetched, err := p.git(app, "rev-parse", "FETCH_HEAD")
	if err != nil {
		return err
	}
	if fetched == head {
		p.commits[app] = head
		return nil
	}
	p.moved[app] = true
	p.addRef(KindUpdateApp, app, branch, fmt.Sprintf("origin/%s is at %s, apps/%s is at %s",
		fetchRef(branch), short(fetched), app, short(head)))
	return nil
}

// fetchRef is what update fetches: branch, or the remote's HEAD.
func fetchRef(branch string) string {
	if branch == "" {
		return "HEAD"
	}
	return branch
}

func (p *prober) switchApp(app, branch, want string) error {
	on := "a detached HEAD"
	if branch != "" {
		on = branch
	}
	reason := fmt.Sprintf("on %s, weg.toml wants %s", on, want)
	dirty, err := p.git(app, "status", "--porcelain")
	if err != nil {
		return err
	}
	if dirty != "" {
		reason += "; it has uncommitted changes, which stop the switch"
	}
	p.moved[app] = true
	p.addRef(KindSwitchApp, app, want, reason)
	return nil
}

// headOn returns the branch app's HEAD names, "" when it is detached, and
// whether a detached HEAD is at the commit the local tag ref points at. A
// tag in weg.toml's branch pins the app: clone --branch and switchApp leave
// it detached there.
func headOn(ctx context.Context, r run.Runner, b Bench, app, ref string) (string, bool, error) {
	// A detached HEAD has no symbolic ref.
	if branch, err := gitOutput(ctx, r, b, app, "symbolic-ref", "--short", "HEAD"); err == nil {
		return branch, false, nil
	}
	at, err := atTag(ctx, r, b, app, ref)
	return "", at, err
}

// atTag reports whether app's HEAD is at the commit the local tag ref
// points at; an annotated tag counts at the commit it tags.
func atTag(ctx context.Context, r run.Runner, b Bench, app, ref string) (bool, error) {
	tag := "refs/tags/" + ref
	out, err := gitOutput(ctx, r, b, app, "for-each-ref", "--points-at=HEAD", "--format=%(refname)", tag)
	if err != nil {
		return false, err
	}
	return slices.Contains(strings.Split(out, "\n"), tag), nil
}

// git runs a git command in app's checkout and returns its trimmed output.
// Optional locks are off, so status does not write the index. Only update's
// fetch writes.
func (p *prober) git(app string, args ...string) (string, error) {
	return gitOutput(p.ctx, p.r, p.b, app, args...)
}

// gitOutput runs git in app's checkout of bench b with optional locks off
// and returns its trimmed output.
func gitOutput(ctx context.Context, r run.Runner, b Bench, app string, args ...string) (string, error) {
	argv := append([]string{"--no-optional-locks", "-C", b.appDir(app)}, args...)
	out, err := r.Output(ctx, run.Cmd{Name: "git", Args: argv})
	if err != nil {
		return "", errs.Failure(errs.CodeGit, "git "+strings.Join(args, " ")+" in apps/"+app, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// pythonEnv: env/ is a virtual environment of the profile's Python.
func (p *prober) pythonEnv() error {
	cfg := filepath.Join(p.b.Dir, "env", "pyvenv.cfg")
	have, err := venvPython(cfg)
	if err != nil {
		return err
	}
	switch {
	case have == "":
		p.add(KindPythonEnv, "", "env/ has no virtual environment")
	case have != p.b.Profile.Python:
		p.add(KindPythonEnv, "", fmt.Sprintf("env/ has Python %s, Frappe v%d needs %s",
			have, p.b.Profile.Major, p.b.Profile.Python))
	default:
		return nil
	}
	p.newEnv = true
	return nil
}

// venvPython returns the major.minor Python of the pyvenv.cfg at path, or
// "" when the file is missing or names none. venv writes "version", uv
// writes "version_info".
func venvPython(path string) (string, error) {
	data, err := readFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		key, value, ok := strings.Cut(sc.Text(), "=")
		key = strings.TrimSpace(key)
		if !ok || (key != "version" && key != "version_info") {
			continue
		}
		parts := strings.SplitN(strings.TrimSpace(value), ".", 3)
		if len(parts) >= 2 {
			return parts[0] + "." + parts[1], nil
		}
	}
	return "", nil
}

// pythonInstall: each app's Python package is installed at its commit.
func (p *prober) pythonInstall() error {
	installed := map[string]string{}
	if p.st.Env != nil {
		installed = p.st.Env.Installed
	}
	for _, app := range p.b.included() {
		if reason := p.stale(app, installed[app], "installed", p.newEnv); reason != "" {
			p.add(KindPythonInstall, app, reason)
		}
	}
	return nil
}

// nodeInstall: each app with a package.json has its Node packages
// installed at its commit. An app this plan fetches is planned too; the
// step does nothing when the app has no package.json.
func (p *prober) nodeInstall() error {
	installed := map[string]string{}
	if p.st.Env != nil {
		installed = p.st.Env.NodeInstalled
	}
	for _, app := range p.b.included() {
		if !p.moved[app] && !exists(filepath.Join(p.b.appDir(app), "package.json")) {
			continue
		}
		if reason := p.stale(app, installed[app], "Node packages installed", false); reason != "" {
			p.add(KindNodeInstall, app, reason)
		}
	}
	return nil
}

// build: the assets were built at every app's current commit.
func (p *prober) build() error {
	built := map[string]string{}
	if p.st.Env != nil {
		built = p.st.Env.Built
	}
	var stale []string
	for _, app := range p.b.included() {
		if p.moved[app] || built[app] != p.commits[app] {
			stale = append(stale, app)
		}
	}
	if len(stale) > 0 {
		p.add(KindBuild, "", "assets not built at the current commit of "+strings.Join(stale, ", "))
	}
	return nil
}

// stale returns why app's recorded fingerprint for what is outdated, or ""
// when it matches the app's commit. newEnv marks a step the rebuilt
// virtual environment invalidates.
func (p *prober) stale(app, recorded, what string, newEnv bool) string {
	switch {
	case p.moved[app]:
		return "apps/" + app + " changes in this sync"
	case newEnv:
		return "env/ is rebuilt in this sync"
	case recorded == "":
		return "not " + what + " yet"
	case recorded != p.commits[app]:
		return fmt.Sprintf("%s at %s, apps/%s is at %s", what, short(recorded), app, short(p.commits[app]))
	}
	return ""
}

// short abbreviates a commit for a reason.
func short(commit string) string {
	if len(commit) > 12 && !strings.HasPrefix(commit, "link:") {
		return commit[:12]
	}
	return commit
}
