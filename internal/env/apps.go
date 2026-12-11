package env

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/project"
	"github.com/gavindsouza/weg/internal/run"
)

// AddApp lists app name in weg.toml's [apps] and returns the bench with it.
// The file keeps its comments and every other table. Nothing is fetched or
// installed: the caller plans and applies that, as sync does.
func AddApp(b Bench, name string, app wegtoml.AppSettings) (Bench, error) {
	nb, doc, err := withApp(b, name, app)
	if err != nil {
		return Bench{}, err
	}
	if err := doc.Save(); err != nil {
		return Bench{}, err
	}
	return nb, nil
}

// PreviewApp returns the bench AddApp would return, and writes nothing.
func PreviewApp(b Bench, name string, app wegtoml.AppSettings) (Bench, error) {
	nb, _, err := withApp(b, name, app)
	return nb, err
}

// withApp edits weg.toml as it is on disk in memory only, and returns the
// bench with the app and the edited document.
func withApp(b Bench, name string, app wegtoml.AppSettings) (Bench, *wegtoml.Doc, error) {
	doc, err := wegtoml.Open(b.Project.Config)
	if err != nil {
		return Bench{}, nil, err
	}
	if err = doc.AddApp(name, app); err != nil {
		return Bench{}, nil, err
	}
	cfg, err := doc.Config()
	if err != nil {
		return Bench{}, nil, err
	}
	if b.Project.Layout == project.App {
		// b.Apps already holds the project's own app; cfg gets it back.
		if _, err = ownApp(b.Project, &cfg); err != nil {
			return Bench{}, nil, err
		}
	}
	b.Config = cfg
	b.Apps = append(slices.Clone(b.Apps), name)
	return b, doc, nil
}

// RemoveApp removes app name from the bench: its Python package, its
// [apps] table, its line in apps.txt, its checkout and what the state
// recorded for it. It refuses, before changing anything, an app a site
// still has (exit 3, naming the uninstall command for each site) and a
// checkout with uncommitted changes. frappe cannot be removed.
//
// An app that links to a directory (path in weg.toml) loses only the link.
func RemoveApp(ctx context.Context, r run.Runner, b Bench, name string, opts ApplyOptions) error {
	a := &applier{ctx: ctx, r: r, b: b, opts: opts}
	if err := a.refuseRemoval(name); err != nil {
		return err
	}
	dir := b.appDir(name)
	linked := b.linkTarget(name) != ""
	var err error
	if fsutil.FileExists(filepath.Join(b.Dir, "env", "bin", "python")) {
		argv := []string{"uv", "pip", "uninstall", "--python", filepath.Join("env", "bin", "python"), name}
		if err = a.envRun("uninstall the Python package of "+name, argv, b.Dir); err != nil {
			return err
		}
	}
	if err = editConfig(b, func(d *wegtoml.Doc) (bool, error) { return true, d.RemoveApp(name) }); err != nil {
		return err
	}
	if err = writeText(b.appsTxtPath(), appsTxt(withoutApp(b, name))); err != nil {
		return err
	}
	if err = removeCheckout(dir, linked); err != nil {
		return err
	}
	return state.Update(b.Project.Root, func(s *state.State) error { s.ForgetApp(name); return nil })
}

// withoutApp returns b without the app name, as weg.toml reads once its
// table is gone.
func withoutApp(b Bench, name string) Bench {
	kept := make(map[string]wegtoml.AppSettings, len(b.Config.Apps))
	for k, v := range b.Config.Apps {
		if k != name {
			kept[k] = v
		}
	}
	b.Config.Apps = kept
	b.Apps = slices.DeleteFunc(slices.Clone(b.Apps), func(n string) bool { return n == name })
	return b
}

// refuseRemoval refuses what RemoveApp must not do, before it changes
// anything.
func (a *applier) refuseRemoval(name string) error {
	if name == frappeApp {
		return errs.Usage(errs.CodeUsage, "frappe is part of every bench and cannot be removed")
	}
	if _, ok := a.b.Config.Apps[name]; !ok {
		return errs.Usage(errs.CodeUsage, "weg.toml lists no app "+name)
	}
	if a.b.isOwnApp(name) {
		return errs.Usage(errs.CodeUsage, name+" is the project's own app and cannot be removed from its bench")
	}
	st, err := state.Load(a.b.Project.Root)
	if err != nil {
		return err
	}
	if err = refuseInstalled(a.b, st, name); err != nil {
		return err
	}
	if a.b.linkTarget(name) == "" && fsutil.DirExists(a.b.appDir(name)) {
		return a.refuseDirtyRemoval(name)
	}
	return nil
}

// removeCheckout deletes apps/<name>: the checkout, or only the link of an
// app that links to another directory.
func removeCheckout(dir string, linked bool) error {
	if info, err := os.Lstat(dir); err == nil && (linked || info.Mode()&os.ModeSymlink != 0) {
		return fsutil.Remove(dir)
	}
	return fsutil.RemoveAll(dir)
}

// refuseInstalled refuses an app that a site of weg.toml or of the state
// has, and names the command that removes it from each.
func refuseInstalled(b Bench, st *state.State, app string) error {
	var sites []string
	for _, s := range b.Config.Sites {
		if slices.Contains(s.Apps, app) {
			sites = append(sites, s.Name)
		}
	}
	for site, apps := range st.SiteApps {
		if slices.Contains(apps, app) && !slices.Contains(sites, site) {
			sites = append(sites, site)
		}
	}
	if len(sites) == 0 {
		return nil
	}
	slices.Sort(sites)
	var cmds []string
	for _, s := range sites {
		cmds = append(cmds, fmt.Sprintf("weg site uninstall-app %s %s", s, app))
	}
	return errs.Refused(errs.CodeNeedsConfirmation, fmt.Sprintf(
		"app %s is installed on %s; nothing was removed. Remove it from each site first:\n  %s",
		app, strings.Join(sites, ", "), strings.Join(cmds, "\n  ")))
}

// refuseDirtyRemoval refuses a checkout whose deletion would lose changes.
func (a *applier) refuseDirtyRemoval(app string) error {
	dirty, err := gitOutput(a.ctx, a.r, a.b, app, "status", "--porcelain")
	if err != nil {
		return err
	}
	if dirty != "" {
		return errs.Refused(errs.CodeUncommittedChanges,
			"apps/"+app+" has uncommitted changes; commit or stash them, then run weg remove again")
	}
	return nil
}
