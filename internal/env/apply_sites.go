package env

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/gavindsouza/weg/internal/services"
)

const (
	// defaultRootPassword is the MariaDB root password of a bench whose
	// [services.database] sets none, as weg has always used it.
	defaultRootPassword = "admin"
	// defaultAdminPassword is a new site's Administrator password when
	// its [[sites]] entry sets none.
	defaultAdminPassword = "admin"
	// rootUser is the MariaDB account new-site creates databases with.
	rootUser = "root"
	// dbWait bounds the wait for MariaDB to accept connections.
	dbWait = 60 * time.Second
	// dbPoll spaces the pings while waiting.
	dbPoll = 500 * time.Millisecond
)

// rootPassword returns the bench's MariaDB root password.
func (b Bench) rootPassword() string {
	if pw := b.Config.Services.Database.RootPass; pw != "" {
		return pw
	}
	return defaultRootPassword
}

// startDB starts MariaDB and Redis under the bench's process-compose,
// waits until MariaDB accepts connections and makes sure its root
// password is the configured one. Both keep running after sync.
func (a *applier) startDB(Step) error {
	spec := services.Spec(a.b.Project.Root, a.b.Dir, a.b.Config)
	_, err := services.Start(a.ctx, a.r, services.Bench{Root: a.b.Project.Root, Dir: a.b.Dir}, spec, services.StartOptions{
		Only:     services.DatabaseServices(),
		Progress: a.opts.Progress,
		Getenv:   a.opts.Getenv,
	})
	if err != nil {
		return err
	}
	if err = a.waitDB(); err != nil {
		return err
	}
	if err = a.ensureRootPassword(); err != nil {
		return err
	}
	progressf(a.opts.Progress, "MariaDB and Redis keep running after sync; weg stop stops them.\n")
	return nil
}

// WaitDB waits, as sync does after starting it, until b's MariaDB accepts
// connections on its socket, giving up after a minute. process-compose
// lists mariadbd as running while InnoDB is still starting.
func WaitDB(ctx context.Context, r run.Runner, b Bench) error {
	return (&applier{ctx: ctx, r: r, b: b}).waitDB()
}

// waitDB pings MariaDB until it accepts connections on its socket. A ping
// succeeds even when access is denied, so it needs no password.
func (a *applier) waitDB() error {
	deadline := time.NewTimer(dbWait)
	defer deadline.Stop()
	tick := time.NewTicker(dbPoll)
	defer tick.Stop()
	for {
		err := a.mariadbAdmin("", "ping")
		if err == nil {
			return nil
		}
		select {
		case <-a.ctx.Done():
			return fmt.Errorf("wait for MariaDB: %w", a.ctx.Err())
		case <-deadline.C:
			return errs.Failure(errs.CodeFailure, fmt.Sprintf(
				"MariaDB did not accept connections on %s within %s", a.b.paths().MariaDBSocket, dbWait), err)
		case <-tick.C:
		}
	}
}

// ensureRootPassword logs in as root with the configured password, and
// on a fresh install, whose root has none, sets it. The password travels
// in MYSQL_PWD and as an argument of mariadb-admin, never in SQL text.
func (a *applier) ensureRootPassword() error {
	pw := a.b.rootPassword()
	if a.mariadbAdmin(pw, "-u", rootUser, "status") == nil {
		return nil
	}
	if err := a.mariadbAdmin("", "-u", rootUser, "password", pw); err != nil {
		return errs.Failure(errs.CodeFailure,
			"the MariaDB root password is not [services.database] root_password, and it could not be set", err)
	}
	if err := a.mariadbAdmin(pw, "-u", rootUser, "status"); err != nil {
		return errs.Failure(errs.CodeFailure, "log in to MariaDB as root after setting its password", err)
	}
	return nil
}

// mariadbAdmin runs devbox's mariadb-admin on the bench's socket, with
// MYSQL_PWD set to pw and every option file ignored.
func (a *applier) mariadbAdmin(pw string, args ...string) error {
	client := filepath.Join(a.b.Dir, ".devbox", "nix", "profile", "default", "bin", "mariadb-admin")
	argv := append([]string{"--no-defaults", "-S", a.b.paths().MariaDBSocket}, args...)
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "MYSQL_PWD=") })
	_, err := a.r.Output(a.ctx, run.Cmd{Name: client, Args: argv, Dir: a.b.Dir, Env: append(env, "MYSQL_PWD="+pw)})
	if err != nil {
		return errs.Failure(errs.CodeFailure, "mariadb-admin "+args[len(args)-1], err)
	}
	return nil
}

// site returns the [[sites]] entry named name.
func (b Bench) site(name string) (wegtoml.SiteConfig, error) {
	for _, s := range b.Config.Sites {
		if s.Name == name {
			return s, nil
		}
	}
	return wegtoml.SiteConfig{}, errs.Failure(errs.CodeConfig, "weg.toml lists no site "+name, nil)
}

// newSite creates a site. One whose site_config.json exists, left by a run
// that stopped before its apps were installed, is resumed, not re-created.
func (a *applier) newSite(s Step) error {
	site, err := a.b.site(s.Target)
	if err != nil {
		return err
	}
	if fsutil.FileExists(a.b.siteConfigPath(site.Name)) {
		progressf(a.opts.Progress, "Site %s exists; resuming its config and apps\n", site.Name)
	} else {
		admin := site.AdminPass
		if admin == "" {
			admin = defaultAdminPassword
		}
		args := frappe.NewSite(site.Name, admin, rootUser, a.b.rootPassword(), a.b.paths().MariaDBSocket)
		if err = a.bench("create site "+site.Name, args); err != nil {
			return err
		}
	}
	return a.done(func(st *state.State) { st.Sites = addName(st.Sites, site.Name) })
}

// siteConfig merges the site's [sites.config] into its site_config.json.
func (a *applier) siteConfig(s Step) error {
	site, err := a.b.site(s.Target)
	if err != nil {
		return err
	}
	_, err = siteconfig.Merge(a.b.siteConfigPath(site.Name), site.Config)
	return err
}

// installApps installs the site's configured apps weg has not installed
// on it yet.
func (a *applier) installApps(s Step) error {
	site, err := a.b.site(s.Target)
	if err != nil {
		return err
	}
	st, err := state.Load(a.b.Project.Root)
	if err != nil {
		return err
	}
	var missing []string
	for _, app := range site.Apps {
		if app != frappeApp && !a.b.Config.Apps[app].Excluded && !slices.Contains(st.SiteApps[site.Name], app) {
			missing = append(missing, app)
		}
	}
	if len(missing) > 0 {
		if err = a.bench("install "+strings.Join(missing, ", ")+" on "+site.Name,
			frappe.InstallApps(site.Name, missing)); err != nil {
			return err
		}
	}
	return a.done(func(st *state.State) {
		if st.SiteApps == nil {
			st.SiteApps = map[string][]string{}
		}
		for _, app := range missing {
			st.SiteApps[site.Name] = addName(st.SiteApps[site.Name], app)
		}
	})
}

// migrate migrates a site, holding its migrate lock so no other weg
// migrates it at the same time.
func (a *applier) migrate(s Step) (err error) {
	lock, err := fsutil.Lock(filepath.Join(a.b.Project.Root, ".weg", "run", "migrate-"+s.Target+".lock"))
	if err != nil {
		return errs.Failure(errs.CodeFailure, "lock the migrate of "+s.Target, err)
	}
	defer func() {
		if uerr := lock.Unlock(); uerr != nil {
			err = errors.Join(err, errs.Failure(errs.CodeFailure, "unlock the migrate of "+s.Target, uerr))
		}
	}()
	return a.bench("migrate "+s.Target, frappe.Migrate(s.Target))
}
