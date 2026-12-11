package env

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/services"
)

const (
	// pingWait bounds the wait for every site to answer ping after start.
	pingWait = 120 * time.Second
	// pingPoll spaces the pings while waiting.
	pingPoll = time.Second
	// socketDial bounds the probe of a database socket.
	socketDial = time.Second
)

// changer carries one ApplyVersionChange.
type changer struct {
	*applier
	// from and to are the Frappe majors of the change; back is set when
	// it goes back to a lower one.
	from, to string
	back     bool
	// dbUp is set once MariaDB and Redis are known to answer in this run.
	dbUp bool
	// records are what the running step changes in the state, in order.
	records []func(*state.State)
}

// step carries out s and, once it has run, records it as done together
// with what it changed. Going back records only await-restore: its code
// steps are idempotent and always run again, so no done list can skip
// them for code that moved since. Going back from a stopped change also
// forgets the code steps that change recorded, so a change forward run
// after it moves the code again; its stop and backups stay done.
func (c *changer) step(ctx context.Context, s Step) error {
	progressf(c.opts.Progress, "==> %s\n", stepName(s))
	c.records = nil
	err := c.run1(ctx, s)
	if cerr := c.ctx.Err(); err != nil && cerr != nil {
		return fmt.Errorf("the version change stopped during %s; run sync again to continue: %w", stepName(s), cerr)
	}
	if err != nil {
		if errs.ExitCode(err) == errs.ExitFailure {
			progressf(c.opts.Progress, "The version change stopped in %s; once the cause is fixed, "+
				"the same weg sync continues from there.\n", stepName(s))
		}
		return err
	}
	return state.Update(c.b.Project.Root, func(st *state.State) error {
		c.recordDone(st, s)
		return nil
	})
}

// recordDone records in st that s has run, with what it changed.
func (c *changer) recordDone(st *state.State, s Step) {
	if !c.back && (st.VersionChange == nil || st.VersionChange.From != c.from || st.VersionChange.To != c.to) {
		st.VersionChange = &state.VersionChange{From: c.from, To: c.to}
	}
	if rec := st.VersionChange; c.back && rec != nil && !rec.Completed {
		rec.Done = slices.DeleteFunc(rec.Done, func(id string) bool {
			return id != string(KindStopAppServices) && !strings.HasPrefix(id, string(KindBackup)+":")
		})
	}
	if st.VersionChange != nil && (!c.back || s.Kind == KindAwaitRestore) {
		st.VersionChange.Done = addName(st.VersionChange.Done, s.ID)
	}
	for _, record := range c.records {
		record(st)
	}
}

// run1 dispatches s to the function that carries out its kind.
func (c *changer) run1(ctx context.Context, s Step) error {
	switch s.Kind {
	case KindStopAppServices:
		return c.stopAppServices()
	case KindBackup:
		return c.backupSite(s.Target)
	case KindSwitch:
		return c.switchTo(s.Target)
	case KindSwitchBack:
		return c.switchBack(s.Target)
	case KindPythonEnv:
		return c.pythonEnv()
	case KindNode:
		return c.node(s)
	case KindBuild:
		return c.sub((*applier).build, s)
	case KindCheckServices:
		return c.checkServices()
	case KindMigrate:
		return c.migrateSite(s.Target)
	case KindRemoveFlowServer:
		return c.removeFlowServer()
	case KindAwaitRestore:
		return c.awaitRestore()
	case KindStart:
		return c.start(ctx)
	case KindLayout, KindDevbox, KindServiceConfig, KindCompose, KindCommonConfig, KindFetchApp, KindSwitchApp,
		KindUpdateApp, KindAppsTxt, KindPythonInstall, KindNodeInstall, KindStartDB, KindNewSite, KindSiteConfig,
		KindInstallApps:
	}
	return errs.Failure(errs.CodeFailure, s.ID+" is not a step of a Frappe version change", nil)
}

// note adds what the running step changes in the state.
func (c *changer) note(record func(*state.State)) {
	c.records = append(c.records, record)
}

// sub runs one of sync's own steps as part of the running step and keeps
// what it records.
func (c *changer) sub(fn stepFunc, s Step) error {
	c.record = nil
	if err := fn(c.applier, s); err != nil {
		return err
	}
	if c.record != nil {
		c.note(c.record)
		c.record = nil
	}
	return nil
}

// stopAppServices stops the app services over the socket and makes sure
// MariaDB and Redis run: a bench that is not running gets only those. A
// change forward records each cloned app's branch and commit and whether
// sites/flow-server exists, once, before anything moves; going back keeps
// what the change recorded.
func (c *changer) stopAppServices() error {
	sb := services.Bench{Root: c.b.Project.Root, Dir: c.b.Dir}
	up, err := services.Answers(c.ctx, sb)
	if err != nil {
		return err
	}
	status, err := services.StatusOf(c.ctx, c.r, sb)
	if err != nil {
		return err
	}
	orphaned := func(p services.Proc) bool { return p.Status == services.StateOrphaned }
	if !up && slices.ContainsFunc(status.Processes, orphaned) {
		return errs.Failure(errs.CodeFailure, "the bench's services run without the process-compose that started "+
			"them; run weg stop, then weg sync --allow-version-change again", nil)
	}
	if names := appProcesses(status, c.b, true); len(names) > 0 {
		progressf(c.opts.Progress, "Stopping %s; MariaDB and Redis stay up\n", strings.Join(names, ", "))
		if err = services.StopProcesses(c.ctx, c.r, sb, names); err != nil {
			return err
		}
	}
	if err = c.startDB(Step{}); err != nil {
		return err
	}
	c.dbUp = true
	if c.back {
		return nil
	}
	apps, err := c.appRefs()
	if err != nil {
		return err
	}
	flow := exists(c.flowServer())
	c.note(func(st *state.State) {
		if st.VersionChange.Apps == nil {
			st.VersionChange.Apps, st.VersionChange.FlowServerExisted = apps, flow
		}
	})
	return nil
}

// appProcesses returns the bench's app services that run, or with running
// false those that do not, as status lists them.
func appProcesses(status services.Status, b Bench, running bool) []string {
	var out []string
	for _, name := range services.AppServices(b.Config) {
		isRunning := slices.ContainsFunc(status.Processes, func(p services.Proc) bool {
			return p.Name == name && p.Status == services.StateRunning
		})
		if isRunning == running {
			out = append(out, name)
		}
	}
	return out
}

// appRefs returns the branch and commit of every cloned app.
func (c *changer) appRefs() (map[string]state.AppRef, error) {
	refs := map[string]state.AppRef{}
	for _, app := range c.b.included() {
		if c.b.linkTarget(app) != "" {
			continue
		}
		// A detached HEAD has no symbolic ref.
		branch, err := gitOutput(c.ctx, c.r, c.b, app, "symbolic-ref", "--short", "HEAD")
		if err != nil {
			branch = ""
		}
		commit, err := gitOutput(c.ctx, c.r, c.b, app, "rev-parse", "HEAD")
		if err != nil {
			return nil, err
		}
		refs[app] = state.AppRef{Branch: branch, Commit: commit}
	}
	return refs, nil
}

func (c *changer) flowServer() string {
	return filepath.Join(c.b.Frappe.SitesDir(), "flow-server")
}

// backupSite backs site up and records the backup. A backup this change
// recorded already is kept and never taken again while its files exist, so
// a rerun after migrate cannot replace it with one of the new version.
func (c *changer) backupSite(name string) error {
	st, err := state.Load(c.b.Project.Root)
	if err != nil {
		return err
	}
	if rec := st.VersionChange; rec != nil && rec.From == c.from && rec.To == c.to {
		if bk, ok := rec.Backups[name]; ok {
			if backupOnDisk(c.b, bk) {
				progressf(c.opts.Progress, "The backup of %s this change took is kept\n", name)
				return nil
			}
			progressf(c.opts.Progress, "The backup of %s this change took is gone from %s; taking it again\n", name, bk.Dir)
		}
	}
	if err = c.ensureDB(); err != nil {
		return err
	}
	bk, err := c.backup(name)
	if err != nil {
		return err
	}
	c.note(func(st *state.State) {
		if st.VersionChange.Backups == nil {
			st.VersionChange.Backups = map[string]state.Backup{}
		}
		if old, ok := st.VersionChange.Backups[name]; !ok || !backupOnDisk(c.b, old) {
			st.VersionChange.Backups[name] = bk
		}
	})
	return nil
}

// switchTo moves app to the branch or tag of the new version, unless an
// earlier run did.
func (c *changer) switchTo(app string) error {
	branch := versionBranch(c.b, app)
	on, tag, err := headOn(c.ctx, c.r, c.b, app, branch)
	if err != nil {
		return err
	}
	if on == branch || tag {
		return nil
	}
	return c.switchApp(Step{Target: app, Ref: branch})
}

// switchBack returns app to the branch and commit recorded before the
// change. Lockfile changes are checked out again first and any other
// change to a tracked file refuses; the untracked files the new version
// left are listed, then cleaned.
func (c *changer) switchBack(app string) error {
	st, err := state.Load(c.b.Project.Root)
	if err != nil {
		return err
	}
	ref := st.VersionChange.Apps[app]
	if err = c.resetLockfiles(app, true); err != nil {
		return err
	}
	to := []string{"switch", "--detach", ref.Commit}
	if ref.Branch != "" {
		to = []string{"switch", "-C", ref.Branch, ref.Commit}
	}
	if err = c.gitSteps(app, to); err != nil {
		return err
	}
	listing, err := gitOutput(c.ctx, c.r, c.b, app, "clean", "-n", "-d")
	if err != nil {
		return err
	}
	if listing != "" {
		progressf(c.opts.Progress, "Cleaning apps/%s:\n%s\n", app, listing)
	}
	return c.gitSteps(app, []string{"clean", "-fd"})
}

// resetLockfiles checks out again the yarn.lock files, nested ones
// included, that yarn install rewrote in app, and logs them. Any other
// change fails, except untracked files when untrackedOK is set. A path
// app outside git is not checked.
func (c *changer) resetLockfiles(app string, untrackedOK bool) error {
	if !exists(filepath.Join(c.b.appDir(app), ".git")) {
		return nil
	}
	argv := []string{"--no-optional-locks", "-C", c.b.appDir(app), "status", "--porcelain"}
	out, err := c.r.Output(c.ctx, run.Cmd{Name: "git", Args: argv})
	if err != nil {
		return errs.Failure(errs.CodeGit, "git status --porcelain in apps/"+app, err)
	}
	var locks, other []string
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if len(line) < 4 {
			continue
		}
		code, path := line[:2], line[3:]
		switch {
		case code == "??" && untrackedOK:
		case code != "??" && !strings.Contains(path, " -> ") && filepath.Base(path) == "yarn.lock":
			locks = append(locks, path)
		default:
			other = append(other, strings.TrimSpace(line))
		}
	}
	if len(other) > 0 {
		return errs.Failure(errs.CodeUncommittedChanges, fmt.Sprintf(
			"apps/%s has changes besides its lockfiles: %s; commit or discard them, then run weg sync "+
				"--allow-version-change again", app, listed(other)), nil)
	}
	if len(locks) == 0 {
		return nil
	}
	if err = c.gitSteps(app, append([]string{"checkout", "--"}, locks...)); err != nil {
		return err
	}
	progressf(c.opts.Progress, "Checked out again in apps/%s what yarn install rewrote: %s\n",
		app, strings.Join(locks, ", "))
	return nil
}

// pythonEnv writes devbox.json for the new profile and installs it, puts
// a virtual environment of the profile's Python at env/ and installs every
// app into it, in apps.txt order. The old env/ moves to env.<from>; going
// back moves an env.<to> of the right Python back instead of building one.
func (c *changer) pythonEnv() error {
	if err := c.sub((*applier).devbox, Step{}); err != nil {
		return err
	}
	reused, err := c.placeEnv()
	if err != nil {
		return err
	}
	py := c.b.Profile.Python
	c.note(func(st *state.State) {
		env := envOf(st)
		env.Python, env.Installed = py, nil
	})
	for _, app := range c.b.included() {
		if !reused {
			if err = c.sub((*applier).pythonInstall, Step{Target: app}); err != nil {
				return err
			}
			continue
		}
		commit, err := c.commit(app)
		if err != nil {
			return err
		}
		c.note(func(st *state.State) { setCommit(&envOf(st).Installed, app, commit) })
	}
	return nil
}

// placeEnv leaves at env/ a virtual environment of the profile's Python
// and reports whether it is one an earlier change set aside, whose
// packages are installed already. An env/ of that Python is kept: an
// earlier run of the step made it.
func (c *changer) placeEnv() (reused bool, err error) {
	dir := filepath.Join(c.b.Dir, "env")
	py := c.b.Profile.Python
	have, err := venvPython(filepath.Join(dir, "pyvenv.cfg"))
	if err != nil || have == py {
		return false, err
	}
	if exists(dir) {
		aside := dir + "." + c.from
		// A copy an earlier change set aside is replaced.
		if err = fsutil.RemoveAll(aside); err != nil {
			return false, errs.Failure(errs.CodeFailure, "remove env."+c.from, err)
		}
		progressf(c.opts.Progress, "Moving env/ aside to env.%s\n", c.from)
		if err = fsutil.Rename(dir, aside); err != nil {
			return false, errs.Failure(errs.CodeFailure, "move env/ aside", err)
		}
	}
	keep := dir + "." + c.to
	if c.back {
		if kept, kerr := venvPython(filepath.Join(keep, "pyvenv.cfg")); kerr == nil && kept == py {
			progressf(c.opts.Progress, "Moving env.%s back to env/\n", c.to)
			if err = fsutil.Rename(keep, dir); err != nil {
				return false, errs.Failure(errs.CodeFailure, "move env."+c.to+" back", err)
			}
			return true, nil
		}
	}
	return false, c.createVenv(py)
}

// node installs app's Node packages with the new Node, then checks out
// again the lockfiles yarn rewrote; any other change fails the step.
func (c *changer) node(s Step) error {
	if err := c.sub((*applier).nodeInstall, s); err != nil {
		return err
	}
	return c.resetLockfiles(s.Target, false)
}

// checkServices makes sure MariaDB and Redis answer on their sockets,
// starting them when either does not.
func (c *changer) checkServices() error {
	l := c.b.paths()
	if c.answers(l.MariaDBSocket) && c.answers(l.RedisSocket) {
		c.dbUp = true
		return nil
	}
	progressf(c.opts.Progress, "MariaDB or Redis does not answer; starting them\n")
	if err := c.startDB(Step{}); err != nil {
		return err
	}
	c.dbUp = true
	return nil
}

// ensureDB runs checkServices once per run, for a step that needs the
// database after a rerun skipped the steps that started it.
func (c *changer) ensureDB() error {
	if c.dbUp {
		return nil
	}
	return c.checkServices()
}

// answers reports whether something accepts connections on sock.
func (c *changer) answers(sock string) bool {
	d := net.Dialer{Timeout: socketDial}
	conn, err := d.DialContext(c.ctx, "unix", sock)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// migrateSite runs Frappe's migrate on site, in its own process group as
// every tool runs, holding weg's lock for the site. A held lock, weg's or
// Frappe's bench_migrate lock, stops the step; neither is ever deleted.
// It never runs bench migrate-env, which flushes Redis and deletes env/.
func (c *changer) migrateSite(name string) (err error) {
	path := filepath.Join(c.b.Project.Root, ".weg", "run", "migrate-"+name+".lock")
	lock, ok, err := fsutil.TryLock(path)
	if err != nil {
		return errs.Failure(errs.CodeFailure, "lock the migrate of "+name, err)
	}
	if !ok {
		return errs.Failure(errs.CodeFailure, "a migrate is still running on "+name+": .weg/run/migrate-"+name+
			".lock is held", nil)
	}
	defer func() {
		if uerr := lock.Unlock(); uerr != nil {
			err = errors.Join(err, errs.Failure(errs.CodeFailure, "unlock the migrate of "+name, uerr))
		}
	}()
	held, err := benchMigrateHeld(c.b, name)
	if err != nil {
		return err
	}
	if held {
		return errs.Failure(errs.CodeFailure, "a migrate is still running on "+name+": sites/"+name+
			"/locks/bench_migrate.lock is held", nil)
	}
	if err = c.ensureDB(); err != nil {
		return err
	}
	return c.bench("migrate "+name, frappe.Migrate(name))
}

// benchMigrateHeld probes Frappe's bench_migrate lock of site without
// blocking and releases it at once. A lock file that does not exist is not
// held, and none is created or deleted.
func benchMigrateHeld(b Bench, name string) (bool, error) {
	path := filepath.Join(b.Frappe.SitesDir(), name, "locks", "bench_migrate.lock")
	if !fsutil.FileExists(path) {
		return false, nil
	}
	lock, ok, err := fsutil.TryLock(path)
	if err != nil {
		return false, errs.Failure(errs.CodeFailure, "probe sites/"+name+"/locks/bench_migrate.lock", err)
	}
	if !ok {
		return true, nil
	}
	if err = lock.Unlock(); err != nil {
		return false, errs.Failure(errs.CodeFailure, "release the probe of sites/"+name+"/locks/bench_migrate.lock", err)
	}
	return false, nil
}

// removeFlowServer removes the sites/flow-server the change created.
func (c *changer) removeFlowServer() error {
	if !exists(c.flowServer()) {
		return nil
	}
	progressf(c.opts.Progress, "Removing sites/flow-server, which the change created\n")
	if err := fsutil.RemoveAll(c.flowServer()); err != nil {
		return errs.Failure(errs.CodeFailure, "remove sites/flow-server", err)
	}
	return nil
}

// awaitRestore leaves every site to weg site restore.
func (c *changer) awaitRestore() error {
	sites := diskSites(c.b)
	c.note(func(st *state.State) { st.VersionChange.AwaitingRestore = sites })
	return nil
}

// start starts the app services, over the socket when process-compose
// runs, and waits until every site answers ping. Then the change is
// complete: a change forward stays recorded for going back, and going
// back clears the record.
func (c *changer) start(ctx context.Context) error {
	sb := services.Bench{Root: c.b.Project.Root, Dir: c.b.Dir}
	up, err := services.Answers(ctx, sb)
	if err != nil {
		return err
	}
	if up {
		status, serr := services.StatusOf(ctx, c.r, sb)
		if serr != nil {
			return serr
		}
		if names := appProcesses(status, c.b, false); len(names) > 0 {
			err = services.StartProcesses(ctx, c.r, sb, names)
		}
	} else {
		_, err = services.Start(ctx, c.r, sb, services.Spec(c.b.Project.Root, c.b.Dir, c.b.Config), services.StartOptions{
			Progress: c.opts.Progress,
			Getenv:   c.opts.Getenv,
		})
	}
	if err != nil {
		return err
	}
	if err = c.pingSites(ctx); err != nil {
		return err
	}
	to := c.to
	if c.back {
		c.note(func(st *state.State) { st.VersionChange, st.Frappe = nil, to })
		return nil
	}
	c.note(func(st *state.State) {
		st.VersionChange.Completed, st.VersionChange.Done = true, nil
		st.Frappe = to
	})
	return nil
}

// pingSites waits until every site answers ping on the web port, giving up
// after pingWait in all. The site name goes in the Host header, so it need
// not resolve.
func (c *changer) pingSites(parent context.Context) error {
	web, _ := services.Ports(c.b.Config)
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(web))
	ctx, cancel := context.WithTimeout(parent, pingWait)
	defer cancel()
	for _, name := range diskSites(c.b) {
		if err := pingUntil(ctx, addr, name); err != nil {
			if cerr := parent.Err(); cerr != nil {
				return fmt.Errorf("wait for %s to answer ping: %w", name, cerr)
			}
			return errs.Failure(errs.CodeFailure,
				fmt.Sprintf("%s did not answer ping on %s within %s", name, addr, pingWait), err)
		}
		progressf(c.opts.Progress, "%s answers ping\n", name)
	}
	return nil
}

func pingUntil(ctx context.Context, addr, name string) error {
	tick := time.NewTicker(pingPoll)
	defer tick.Stop()
	for {
		err := site.PingHost(ctx, addr, name)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-tick.C:
		}
	}
}
