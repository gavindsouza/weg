package env

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/siteconfig"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
)

// BackupRoot is where weg keeps the backups it takes, relative to the
// project root. Each backup is a directory
// .weg/backups/<site>/<UTC time as BackupStamp>/ that holds what Frappe's
// backup writes, <stamp>-<site>-database.sql.gz, <stamp>-<site>-files.tar
// and <stamp>-<site>-private-files.tar, next to site_config.json, the
// site's config as it was. The root sits outside the site's own backup
// folder, which Frappe v16 prunes, and .weg/.gitignore keeps it out of
// git. weg never removes a backup; the user does.
const BackupRoot = ".weg/backups"

// BackupStamp is the time layout of a backup directory's name.
const BackupStamp = "20060102T150405Z"

// The names of a backup's files, as patterns inside its directory.
const (
	backupDatabase     = "*-database.sql.gz"
	backupPublicFiles  = "*-files.tar"
	backupPrivateFiles = "*-private-files.tar"
	backupSiteConfig   = "site_config.json"
)

// SiteInfo is one site of a bench as weg sees it.
type SiteInfo struct {
	Name string `json:"name"`
	// Default marks the site commands act on when none is named.
	Default bool `json:"default"`
	// InConfig is set when weg.toml lists the site.
	InConfig bool `json:"in_config"`
	// InState is set when weg created the site.
	InState bool `json:"in_state"`
	// Exists is set when the site has a site_config.json.
	Exists bool `json:"exists"`
	// Apps names the apps weg.toml lists for the site, then the ones weg
	// installed on it that weg.toml no longer lists.
	Apps []string `json:"apps"`
}

// ListSites returns the sites of bench b whose recorded state is st:
// those weg.toml lists, in its order, then those weg created, then any
// other directory under sites/ that holds a site_config.json, by name.
func ListSites(b Bench, st *state.State) []SiteInfo {
	if st == nil {
		st = &state.State{}
	}
	var names []string
	for _, s := range b.Config.Sites {
		names = addName(names, s.Name)
	}
	for _, s := range st.Sites {
		names = addName(names, s)
	}
	for _, s := range diskSites(b) {
		names = addName(names, s)
	}
	def := defaultSite(b.Config.Sites)
	out := make([]SiteInfo, 0, len(names))
	for _, name := range names {
		out = append(out, siteInfo(b, st, name, name == def))
	}
	return out
}

// siteInfo describes the site name of bench b.
func siteInfo(b Bench, st *state.State, name string, isDefault bool) SiteInfo {
	info := SiteInfo{
		Name:    name,
		Default: isDefault,
		InState: slices.Contains(st.Sites, name),
		Exists:  fsutil.FileExists(b.siteConfigPath(name)),
		Apps:    []string{},
	}
	if cfg, err := b.site(name); err == nil {
		info.InConfig = true
		info.Apps = append(info.Apps, cfg.Apps...)
	}
	for _, app := range st.SiteApps[name] {
		info.Apps = addName(info.Apps, app)
	}
	return info
}

// diskSites names the directories under the bench's sites/ that hold a
// site_config.json, by name. A sites/ that cannot be read names none.
func diskSites(b Bench) []string {
	entries, err := os.ReadDir(b.Frappe.SitesDir())
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && checkSiteName(e.Name()) == nil && fsutil.FileExists(b.siteConfigPath(e.Name())) {
			out = append(out, e.Name())
		}
	}
	return out
}

// defaultSite returns the site commands act on when none is named: the
// one with default = true, else the only one. Empty means none.
func defaultSite(sites []wegtoml.SiteConfig) string {
	for _, s := range sites {
		if s.DefaultSite {
			return s.Name
		}
	}
	if len(sites) == 1 {
		return sites[0].Name
	}
	return ""
}

// checkSiteName refuses a name that is not a plain directory under sites/.
func checkSiteName(site string) error {
	if site == "" || site != filepath.Base(site) || strings.HasPrefix(site, ".") {
		return errs.Usage(errs.CodeUsage, "site name "+site+" is not a directory name under sites/")
	}
	return nil
}

// existingSite refuses a site name that is not a plain directory name or
// whose site_config.json is missing.
func existingSite(b Bench, site string) error {
	if err := checkSiteName(site); err != nil {
		return err
	}
	if !fsutil.FileExists(b.siteConfigPath(site)) {
		return errs.Usage(errs.CodeSiteMissing, "site "+site+" has no "+b.siteConfigPath(site))
	}
	return nil
}

// editConfig opens the bench's weg.toml as it is on disk now, applies edit
// and saves the file when edit reports a change. The file is not written
// when edit fails.
func editConfig(b Bench, edit func(*wegtoml.Doc) (changed bool, err error)) error {
	doc, err := wegtoml.Open(b.Project.Config)
	if err != nil {
		return err
	}
	changed, err := edit(doc)
	if err != nil || !changed {
		return err
	}
	return doc.Save()
}

// docSite returns the [[sites]] entry of d named site, and whether d
// lists it.
func docSite(d *wegtoml.Doc, site string) (wegtoml.SiteConfig, bool, error) {
	cfg, err := d.Config()
	if err != nil {
		return wegtoml.SiteConfig{}, false, err
	}
	for _, s := range cfg.Sites {
		if s.Name == site {
			return s, true, nil
		}
	}
	return wegtoml.SiteConfig{}, false, nil
}

// removeListedSite removes site from d when d lists it, and reports
// whether it did.
func removeListedSite(d *wegtoml.Doc, site string) (bool, error) {
	if _, listed, err := docSite(d, site); err != nil || !listed {
		return false, err
	}
	return true, d.RemoveSite(site)
}

// editSiteApps replaces the apps weg.toml lists for site with what change
// returns for a copy of them. A site weg.toml does not list is left alone.
func editSiteApps(b Bench, site string, change func([]string) []string) error {
	return editConfig(b, func(d *wegtoml.Doc) (bool, error) {
		cfg, listed, err := docSite(d, site)
		if err != nil || !listed {
			return false, err
		}
		apps := change(slices.Clone(cfg.Apps))
		if slices.Equal(apps, cfg.Apps) {
			return false, nil
		}
		return true, d.SetSiteApps(site, apps)
	})
}

// CreateSite adds site to weg.toml unless it lists a site of that name,
// then plans the bench and applies only the steps of that site, with the
// database start they need. The weg.toml entry stays when a step fails,
// so a later sync or CreateSite resumes the site. It returns the steps it
// applied.
func CreateSite(ctx context.Context, r run.Runner, b Bench, site wegtoml.SiteConfig, opts ApplyOptions) (Plan, error) {
	if err := checkSiteName(site.Name); err != nil {
		return Plan{}, err
	}
	if _, err := b.site(site.Name); err != nil {
		if err = editConfig(b, func(d *wegtoml.Doc) (bool, error) { return true, d.AddSite(site) }); err != nil {
			return Plan{}, err
		}
		if b, err = Open(b.Dir); err != nil {
			return Plan{}, err
		}
	}
	st, err := state.Load(b.Project.Root)
	if err != nil {
		return Plan{}, err
	}
	plan, err := Compute(ctx, r, b, st)
	if err != nil {
		return Plan{}, err
	}
	plan.Steps = siteSteps(plan.Steps, site.Name)
	if err = Apply(ctx, r, b, plan, opts); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

// siteSteps returns the steps of steps that act on site, after a database
// start when one of them needs it.
func siteSteps(steps []Step, site string) []Step {
	out := []Step{}
	for _, s := range steps {
		if s.Target == site && (s.Kind == KindNewSite || s.Kind == KindSiteConfig || s.Kind == KindInstallApps) {
			out = append(out, s)
		}
	}
	if slices.ContainsFunc(out, func(s Step) bool { return s.Kind.needsDB() }) {
		start := Step{ID: string(KindStartDB), Kind: KindStartDB, Reason: "the steps of " + site + " need MariaDB and Redis"}
		out = append([]Step{start}, out...)
	}
	return out
}

// UseSite makes site the bench's default site in weg.toml.
func UseSite(b Bench, site string) error {
	return editConfig(b, func(d *wegtoml.Doc) (bool, error) { return true, d.SetDefaultSite(site) })
}

// siteApp refuses an app that cannot be installed on or removed from a
// site by name: frappe, which every site has, and an app the bench does
// not hold.
func siteApp(b Bench, app string) error {
	if app == frappeApp {
		return errs.Usage(errs.CodeUsage, "frappe is part of every site and cannot be installed or removed")
	}
	if _, ok := b.Config.Apps[app]; !ok {
		return errs.Usage(errs.CodeUsage, "weg.toml lists no app "+app+"; add it with weg add "+app)
	}
	if b.Config.Apps[app].Excluded {
		return errs.Usage(errs.CodeUsage, "app "+app+" is excluded in weg.toml")
	}
	return nil
}

// removableApp refuses an app that cannot be removed from site by name.
// An app the state records on the site is removable whatever weg.toml
// says of it, since sync names that removal for an app taken out of
// [apps] or marked excluded.
func removableApp(b Bench, site, app string) error {
	if app == frappeApp {
		return siteApp(b, app)
	}
	st, err := state.Load(b.Project.Root)
	if err != nil {
		return err
	}
	if slices.Contains(st.SiteApps[site], app) {
		return nil
	}
	return siteApp(b, app)
}

// InstallApp installs app on site. Once Frappe has installed it, weg.toml
// lists the app for the site, when it lists the site, and the state
// records that weg installed it.
func InstallApp(ctx context.Context, r run.Runner, b Bench, site, app string, opts ApplyOptions) error {
	if err := existingSite(b, site); err != nil {
		return err
	}
	if err := siteApp(b, app); err != nil {
		return err
	}
	if !fsutil.DirExists(b.appDir(app)) {
		return errs.Usage(errs.CodeUsage, "app "+app+" is not fetched yet; run weg sync first")
	}
	a := &applier{ctx: ctx, r: r, b: b, opts: opts}
	if err := a.startDB(Step{}); err != nil {
		return err
	}
	if err := a.bench("install "+app+" on "+site, frappe.InstallApps(site, []string{app})); err != nil {
		return err
	}
	if err := editSiteApps(b, site, func(apps []string) []string { return addName(apps, app) }); err != nil {
		return err
	}
	return state.Update(b.Project.Root, func(st *state.State) error {
		if st.SiteApps == nil {
			st.SiteApps = map[string][]string{}
		}
		st.SiteApps[site] = addName(st.SiteApps[site], app)
		return nil
	})
}

// UninstallApp removes app from site, after backing the site up unless
// skipBackup is set, and returns the backup. Once Frappe has removed it,
// weg.toml no longer lists the app for the site and the state forgets it
// there. A failed removal changes neither.
func UninstallApp(ctx context.Context, r run.Runner, b Bench, site, app string, skipBackup bool,
	opts ApplyOptions,
) (state.Backup, error) {
	if err := existingSite(b, site); err != nil {
		return state.Backup{}, err
	}
	if err := removableApp(b, site, app); err != nil {
		return state.Backup{}, err
	}
	a := &applier{ctx: ctx, r: r, b: b, opts: opts}
	if err := a.startDB(Step{}); err != nil {
		return state.Backup{}, err
	}
	var backup state.Backup
	if !skipBackup {
		var err error
		if backup, err = a.backup(site); err != nil {
			return state.Backup{}, err
		}
	}
	if err := a.bench("remove "+app+" from "+site, frappe.UninstallApp(site, app)); err != nil {
		return backup, err
	}
	if err := editSiteApps(b, site, func(apps []string) []string {
		return slices.DeleteFunc(apps, func(n string) bool { return n == app })
	}); err != nil {
		return backup, err
	}
	return backup, state.Update(b.Project.Root, func(st *state.State) error {
		apps := slices.DeleteFunc(st.SiteApps[site], func(n string) bool { return n == app })
		if len(apps) == 0 {
			delete(st.SiteApps, site)
		} else {
			st.SiteApps[site] = apps
		}
		if len(st.SiteApps) == 0 {
			st.SiteApps = nil
		}
		return nil
	})
}

// BackupSite backs site up into a new directory under BackupRoot, with
// the database started first, and returns what it took.
func BackupSite(ctx context.Context, r run.Runner, b Bench, site string, opts ApplyOptions) (state.Backup, error) {
	if err := existingSite(b, site); err != nil {
		return state.Backup{}, err
	}
	a := &applier{ctx: ctx, r: r, b: b, opts: opts}
	if err := a.startDB(Step{}); err != nil {
		return state.Backup{}, err
	}
	return a.backup(site)
}

// backup runs Frappe's backup of site with files into a new directory
// under BackupRoot, copies the site's site_config.json next to it and
// returns the record. The database must be up.
func (a *applier) backup(site string) (state.Backup, error) {
	now := time.Now
	if a.opts.Now != nil {
		now = a.opts.Now
	}
	dir := filepath.Join(a.b.Project.Root, BackupRoot, site, now().UTC().Format(BackupStamp))
	if fsutil.DirExists(dir) {
		return state.Backup{}, errs.Failure(errs.CodeFailure,
			"a backup of "+site+" was taken this second already; run it again", nil)
	}
	if err := fsutil.MkdirAll(dir); err != nil {
		return state.Backup{}, errs.Failure(errs.CodeFailure, "create "+dir, err)
	}
	progressf(a.opts.Progress, "Backing up %s into %s\n", site, a.b.rel(dir))
	if err := a.bench("back up "+site, frappe.Backup(site, dir)); err != nil {
		return state.Backup{}, err
	}
	if err := siteconfig.Copy(a.b.siteConfigPath(site), filepath.Join(dir, backupSiteConfig)); err != nil {
		return state.Backup{}, err
	}
	return BackupAt(a.b, dir)
}

// BackupAt reads the backup in dir, a directory of bench b, and returns its
// record with every path relative to the project root. A directory without
// a database dump, or with more than one of a kind, is an error.
func BackupAt(b Bench, dir string) (state.Backup, error) {
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(b.Project.Root, dir)
	}
	rec := state.Backup{Dir: b.rel(dir)}
	var err error
	if rec.Database, err = backupFile(b, dir, backupDatabase, nil); err != nil {
		return state.Backup{}, err
	}
	if rec.Database == "" {
		return state.Backup{}, errs.Failure(errs.CodeFailure, "the backup in "+rec.Dir+" holds no "+backupDatabase, nil)
	}
	private := func(name string) bool { return strings.HasSuffix(name, "-private-files.tar") }
	if rec.PublicFiles, err = backupFile(b, dir, backupPublicFiles, private); err != nil {
		return state.Backup{}, err
	}
	if rec.PrivateFiles, err = backupFile(b, dir, backupPrivateFiles, nil); err != nil {
		return state.Backup{}, err
	}
	if fsutil.FileExists(filepath.Join(dir, backupSiteConfig)) {
		rec.SiteConfig = b.rel(filepath.Join(dir, backupSiteConfig))
	}
	return rec, nil
}

// backupFile returns the one file in dir that matches pattern and that
// skip, when set, does not reject, relative to the project root. Empty means
// none matches.
func backupFile(b Bench, dir, pattern string, skip func(string) bool) (string, error) {
	matches, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		return "", errs.Failure(errs.CodeFailure, "read the backup in "+b.rel(dir), err)
	}
	if skip != nil {
		matches = slices.DeleteFunc(matches, func(m string) bool { return skip(filepath.Base(m)) })
	}
	switch len(matches) {
	case 0:
		return "", nil
	case 1:
		return b.rel(matches[0]), nil
	default:
		return "", errs.Failure(errs.CodeFailure, "the backup in "+b.rel(dir)+" holds more than one "+pattern, nil)
	}
}

// rel returns path relative to the project root, which holds .weg, or path
// itself when it is outside the project.
func (b Bench) rel(path string) string {
	r, err := filepath.Rel(b.Project.Root, path)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return path
	}
	return r
}

// abs returns a path of a backup record as an absolute path.
func (b Bench) abs(path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(b.Project.Root, path)
}

// RestoreSite restores site from the backup from. With withConfig it
// first puts back the site_config.json the backup holds, so the site gets
// the database name and credentials it had then. The database is started
// first and restore logs in as root with the bench's root password.
func RestoreSite(ctx context.Context, r run.Runner, b Bench, site string, from state.Backup, withConfig bool,
	opts ApplyOptions,
) error {
	if err := checkSiteName(site); err != nil {
		return err
	}
	if from.Database == "" {
		return errs.Usage(errs.CodeUsage, "the backup names no database dump")
	}
	if withConfig {
		if from.SiteConfig == "" {
			return errs.Usage(errs.CodeUsage, "the backup in "+from.Dir+" holds no site_config.json")
		}
		if err := fsutil.MkdirAll(filepath.Dir(b.siteConfigPath(site))); err != nil {
			return errs.Failure(errs.CodeFailure, "create the directory of "+site, err)
		}
		if err := siteconfig.Copy(b.abs(from.SiteConfig), b.siteConfigPath(site)); err != nil {
			return err
		}
	}
	if err := existingSite(b, site); err != nil {
		return err
	}
	a := &applier{ctx: ctx, r: r, b: b, opts: opts}
	if err := a.startDB(Step{}); err != nil {
		return err
	}
	args := frappe.Restore(site, b.abs(from.Database), b.abs(from.PublicFiles), b.abs(from.PrivateFiles),
		b.rootPassword())
	return a.bench("restore "+site+" from "+from.Dir, args)
}

// DropSite drops site's database and archives its directory, after
// backing it up unless skipBackup is set, and returns the backup. Only
// once Frappe has dropped it does weg.toml lose the site's entry and the
// state forget it; a failed drop changes neither. weg.toml is edited
// first, so a failure between the two leaves the site listed as kept,
// never planned for re-creation.
func DropSite(ctx context.Context, r run.Runner, b Bench, site string, skipBackup bool,
	opts ApplyOptions,
) (state.Backup, error) {
	if err := existingSite(b, site); err != nil {
		return state.Backup{}, err
	}
	// weg.toml must be able to lose the site before anything is dropped.
	if err := editConfig(b, func(d *wegtoml.Doc) (bool, error) {
		_, err := removeListedSite(d, site)
		return false, err
	}); err != nil {
		return state.Backup{}, err
	}
	a := &applier{ctx: ctx, r: r, b: b, opts: opts}
	if err := a.startDB(Step{}); err != nil {
		return state.Backup{}, err
	}
	var backup state.Backup
	if !skipBackup {
		var err error
		if backup, err = a.backup(site); err != nil {
			return state.Backup{}, err
		}
	}
	if err := a.bench("drop "+site, frappe.DropSite(site, b.rootPassword())); err != nil {
		return backup, err
	}
	if err := editConfig(b, func(d *wegtoml.Doc) (bool, error) { return removeListedSite(d, site) }); err != nil {
		return backup, err
	}
	return backup, state.Update(b.Project.Root, func(st *state.State) error { st.ForgetSite(site); return nil })
}
