package env

import (
	"context"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
)

// versionChange returns the change from st's Frappe major to the one b's
// weg.toml asks for, with its steps in ADR 0014's order. Steps a previous
// run of the same change recorded as done are left out. A lower major, or
// the major a stopped change came from, is going back, which backChange
// plans.
func versionChange(b Bench, st *state.State, to string) *VersionChange {
	if goesBack(st.Frappe, to) || backFromStopped(b, st, to) {
		return backChange(b, st, to)
	}
	vc := &VersionChange{From: st.Frappe, To: to, Steps: []Step{}}
	var done []string
	if rec := st.VersionChange; rec != nil && rec.From == vc.From && rec.To == vc.To {
		done = rec.Done
	}
	add := vc.adder(done)
	sites := diskSites(b)
	add(KindStopAppServices, "", "web, workers, scheduler, socketio and the asset watcher stop; MariaDB and Redis stay up")
	for _, site := range sites {
		add(KindBackup, site, "a backup with files into .weg/backups/"+site+"/ before anything changes")
	}
	for _, app := range b.included() {
		if b.linkTarget(app) == "" {
			add(KindSwitch, app, "apps/"+app+" moves to "+versionBranch(b, app))
		}
	}
	add(KindPythonEnv, "", fmt.Sprintf("env/ is rebuilt for Python %s and every app installed again", b.Profile.Python))
	nodeSteps(b, add)
	add(KindBuild, "", "assets built again for the new code")
	add(KindCheckServices, "", "MariaDB and Redis must be up for migrate")
	for _, site := range sites {
		add(KindMigrate, site, "Frappe's migrate moves the site's data to v"+to)
	}
	add(KindStart, "", "app services start and every site must answer ping")
	return vc
}

// backChange plans going back to to, the major the change st records came
// from: from st's Frappe major after a completed change, or from the major
// a stopped one was heading to. Until the code and environment are back
// it plans those steps; once they are, the sites wait for weg site restore
// and the plan holds the build and the start. With no such record it plans
// nothing, and ApplyVersionChange refuses it.
func backChange(b Bench, st *state.State, to string) *VersionChange {
	vc := &VersionChange{From: st.Frappe, To: to, Back: true, Steps: []Step{}}
	rec := st.VersionChange
	if !canGoBack(b, st, to) {
		return vc
	}
	vc.From = rec.To
	// Going back records only await-restore, and the forward steps a
	// stopped change recorded name none of its own.
	add := vc.adder(nil)
	if slices.Contains(rec.Done, string(KindAwaitRestore)) {
		vc.Restoring, vc.AwaitingRestore = true, rec.AwaitingRestore
		add(KindBuild, "", "assets built again with the old code and Node")
		add(KindStart, "", "app services start, every site must answer ping, and the change's record is cleared")
		return vc
	}
	add(KindStopAppServices, "", "web, workers, scheduler, socketio and the asset watcher stop before the code "+
		"moves back; MariaDB and Redis stay up")
	for _, app := range b.included() {
		if ref, ok := rec.Apps[app]; ok && b.linkTarget(app) == "" {
			add(KindSwitchBack, app, fmt.Sprintf("apps/%s returns to %s at %s; untracked files the change left are cleaned",
				app, refName(ref), short(ref.Commit)))
		}
	}
	add(KindPythonEnv, "", fmt.Sprintf("env/ returns to Python %s: env.%s moves back when it is there, else it is rebuilt",
		b.Profile.Python, to))
	nodeSteps(b, add)
	if !rec.FlowServerExisted {
		add(KindRemoveFlowServer, "", "sites/flow-server was created by the change")
	}
	add(KindAwaitRestore, "", "every site waits for weg site restore --from-version-change; no service starts")
	return vc
}

// nodeSteps adds a node step for every app whose Node packages a version
// change installs again.
func nodeSteps(b Bench, add func(Kind, string, string)) {
	for _, app := range b.included() {
		if b.linkTarget(app) == "" || exists(filepath.Join(b.appDir(app), "package.json")) {
			add(KindNode, app, fmt.Sprintf("Node packages installed again with Node %s", b.Profile.Node))
		}
	}
}

// adder returns a function that appends a step to vc unless done names it.
func (vc *VersionChange) adder(done []string) func(Kind, string, string) {
	return func(kind Kind, target, reason string) {
		s := Step{ID: string(kind), Kind: kind, Target: target, Reason: reason}
		if target != "" {
			s.ID += ":" + target
		}
		if !slices.Contains(done, s.ID) {
			vc.Steps = append(vc.Steps, s)
		}
	}
}

// goesBack reports whether to is a lower Frappe major than from.
func goesBack(from, to string) bool {
	f, ferr := strconv.Atoi(from)
	t, terr := strconv.Atoi(to)
	return ferr == nil && terr == nil && t < f
}

// canGoBack reports whether weg can go back to the major to: st records a
// completed change from it to the major the bench runs, or a change from
// it that stopped part way and backFromStopped allows going back from.
func canGoBack(b Bench, st *state.State, to string) bool {
	rec := st.VersionChange
	if rec != nil && rec.Completed && rec.From == to && rec.To == st.Frappe {
		return true
	}
	return backFromStopped(b, st, to)
}

// backFromStopped reports whether st records a change forward from to
// that stopped part way, with the bench still recorded on to, after it
// recorded where every app was and backed up every site on disk. Going
// back then needs nothing the change did not record, however far it got:
// the sites are restored from those backups.
func backFromStopped(b Bench, st *state.State, to string) bool {
	rec := st.VersionChange
	if rec == nil || rec.Completed || rec.From != to || st.Frappe != to ||
		!slices.Contains(rec.Done, string(KindStopAppServices)) {
		return false
	}
	for _, site := range diskSites(b) {
		if _, ok := rec.Backups[site]; !ok {
			return false
		}
	}
	return true
}

// backupOnDisk reports whether bk's database dump and site_config.json
// copy exist, the two files restoring a site needs. weg never deletes a
// backup, but the user may have.
func backupOnDisk(b Bench, bk state.Backup) bool {
	return fsutil.FileExists(b.abs(bk.Database)) && fsutil.FileExists(b.abs(bk.SiteConfig))
}

// refName names where an app was: its branch, or a detached HEAD.
func refName(ref state.AppRef) string {
	if ref.Branch == "" {
		return "a detached HEAD"
	}
	return ref.Branch
}

// versionBranch is the branch app moves to in a version change to b's
// Frappe major: its configured branch, else the profile's.
func versionBranch(b Bench, app string) string {
	if br := b.Config.Apps[app].Branch; br != "" {
		return br
	}
	return b.Profile.Branch
}

// versionChangeOnly refuses a version change step in an ordinary plan.
// Compute never puts one there.
func (*applier) versionChangeOnly(s Step) error {
	return errs.Failure(errs.CodeFailure, s.ID+" runs only as part of a Frappe version change", nil)
}

// checkUnfinished refuses a plan while the version change st records has
// stopped part way and b's weg.toml asks for a major, want, other than the
// one it was heading to: going back once it has left the sites for
// restore, or a change forward that has not completed, unless want is the
// major it came from and backFromStopped allows going back. The code and
// the sites are then between two majors, and an ordinary sync or another
// change would run one major's code on data the other's migrate or
// restore wrote.
func checkUnfinished(b Bench, st *state.State, want string) error {
	rec := st.VersionChange
	switch {
	case rec == nil:
		return nil
	case slices.Contains(rec.Done, string(KindAwaitRestore)) && rec.From != want:
		cmds := make([]string, len(rec.AwaitingRestore))
		for i, site := range rec.AwaitingRestore {
			cmds[i] = "\n  " + RestoreCommand(site)
		}
		return errs.Refused(errs.CodeChangeUnfinished, fmt.Sprintf(
			"going back from Frappe v%s to v%s has put the v%s code back and left the sites for restore, and "+
				"weg.toml now asks for v%s; sync moves nothing. Set the version in weg.toml back to %s, restore "+
				"each site still waiting, then run weg sync to finish going back (docs/version-change.md)%s",
			rec.To, rec.From, rec.From, want, rec.From, strings.Join(cmds, ""))).
			WithHint("set the Frappe version in weg.toml back to " + rec.From)
	case !rec.Completed && rec.To != want && !backFromStopped(b, st, want):
		names := slices.Sorted(maps.Keys(rec.Backups))
		dirs := make([]string, len(names))
		for i, site := range names {
			dirs[i] = site + ": " + rec.Backups[site].Dir
		}
		msg := fmt.Sprintf("the change from Frappe v%s to v%s stopped part way, after %s, and weg.toml now asks "+
			"for v%s; sync moves nothing, since sites may already be migrated to v%s. Set the version in weg.toml "+
			"back to %s and run weg sync --allow-version-change to finish the change; once it has backed up "+
			"every site, going back to v%s restores every site from the change's backups (docs/version-change.md)",
			rec.From, rec.To, lastDone(rec), want, rec.To, rec.To, rec.From)
		if len(dirs) > 0 {
			msg += ":\n  " + strings.Join(dirs, "\n  ")
		}
		return errs.Refused(errs.CodeChangeUnfinished, msg).
			WithHint("set the Frappe version in weg.toml back to " + rec.To)
	}
	return nil
}

// lastDone names the step a stopped change finished last.
func lastDone(rec *state.VersionChange) string {
	if len(rec.Done) == 0 {
		return "no step"
	}
	return rec.Done[len(rec.Done)-1]
}

// RestoreCommand is the command that restores site from the backup the
// recorded Frappe version change took.
func RestoreCommand(site string) string {
	return "weg site restore " + site + " --from-version-change --overwrite"
}

// CheckGoingBack refuses going back to the major b's weg.toml asks for
// unless weg can: st records a completed change from that major, or one
// that stopped part way as backFromStopped allows, and the change backed
// up every site on disk. Once going back has left sites awaiting restore,
// it refuses while any is left.
func CheckGoingBack(b Bench, st *state.State) error {
	to := strconv.Itoa(b.Profile.Major)
	rec := st.VersionChange
	if !canGoBack(b, st, to) {
		return errs.Refused(errs.CodeUnsupportedVersion, fmt.Sprintf(
			"the bench runs Frappe v%s and weg recorded no completed change to it from v%s; "+
				"Frappe does not migrate a database down, so sync cannot go back", st.Frappe, to)).
			WithHint("set the Frappe version in weg.toml back to " + st.Frappe)
	}
	if slices.Contains(rec.Done, string(KindAwaitRestore)) {
		if len(rec.AwaitingRestore) == 0 {
			return nil
		}
		cmds := make([]string, len(rec.AwaitingRestore))
		for i, site := range rec.AwaitingRestore {
			cmds[i] = RestoreCommand(site)
		}
		return errs.Refused(errs.CodeAwaitingRestore, fmt.Sprintf(
			"going back to Frappe v%s left %s awaiting restore; sync starts no service and migrates nothing "+
				"until each is restored:\n  %s", to, strings.Join(rec.AwaitingRestore, ", "), strings.Join(cmds, "\n  ")))
	}
	var missing, gone []string
	for _, site := range diskSites(b) {
		bk, ok := rec.Backups[site]
		switch {
		case !ok:
			missing = append(missing, site)
		case !backupOnDisk(b, bk):
			gone = append(gone, site+" ("+bk.Dir+")")
		}
	}
	if len(missing) > 0 {
		return errs.Refused(errs.CodeNoBackup, fmt.Sprintf(
			"the change from Frappe v%s took no backup of %s, so going back cannot restore it; nothing was changed",
			to, strings.Join(missing, ", ")))
	}
	if len(gone) > 0 {
		return errs.Refused(errs.CodeNoBackup, fmt.Sprintf(
			"the backup files of the change from Frappe v%s are missing for %s, so going back cannot restore it; "+
				"nothing was changed", to, strings.Join(gone, ", ")))
	}
	return nil
}

// ApplyVersionChange carries out the Frappe version change that st and
// b's weg.toml call for, through r: from st's major to weg.toml's, in ADR
// 0014's order, or back to the major the change st records came from,
// completed or stopped. Each step is idempotent and, once a change
// forward has run it, is appended to the change's done list in
// .weg/state.json, so a run that
// stops part way resumes at the step that did not finish. The first step
// creates the change's record. A stopped change refuses any other major.
// Going back is refused by CheckGoingBack's rules, and stops once the
// sites await restore, with the commands on Progress.
// When ctx is cancelled the running tool's group is stopped and the
// context's error returned.
func ApplyVersionChange(ctx context.Context, r run.Runner, b Bench, st *state.State, opts ApplyOptions) error {
	if err := checkSiteConfigs(b); err != nil {
		return err
	}
	to := strconv.Itoa(b.Profile.Major)
	if st == nil || st.Frappe == "" || st.Frappe == to && !backFromStopped(b, st, to) {
		return errs.Failure(errs.CodeFailure, "the bench is not changing its Frappe version", nil)
	}
	if err := checkUnfinished(b, st, to); err != nil {
		return err
	}
	vc := versionChange(b, st, to)
	if vc.Back {
		if err := CheckGoingBack(b, st); err != nil {
			return err
		}
	}
	c := &changer{applier: &applier{ctx: ctx, r: r, b: b, opts: opts}, from: vc.From, to: vc.To, back: vc.Back}
	for _, s := range vc.Steps {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("the version change stopped before %s; run sync again to continue: %w", stepName(s), err)
		}
		if err := c.step(ctx, s); err != nil {
			return err
		}
	}
	if vc.Back && !vc.Restoring {
		restoreNotes(opts.Progress, b, to)
	}
	return nil
}

// restoreNotes tells what going back leaves to the user.
func restoreNotes(w io.Writer, b Bench, to string) {
	progressf(w, "The code and environment are back on Frappe v%s. "+
		"Restore each site from the backup the change took:\n", to)
	for _, site := range diskSites(b) {
		progressf(w, "  %s\n", RestoreCommand(site))
	}
	progressf(w, "Then run weg sync to build the assets and start the services.\n")
}

// VersionChangeBackup returns the backup the Frappe version change st
// records took of site.
func VersionChangeBackup(st *state.State, site string) (state.Backup, error) {
	rec := st.VersionChange
	if rec == nil {
		return state.Backup{}, errs.Usage(errs.CodeNotFound, "no Frappe version change is recorded in .weg/state.json")
	}
	bk, ok := rec.Backups[site]
	if !ok {
		return state.Backup{}, errs.Usage(errs.CodeNotFound, fmt.Sprintf(
			"the Frappe version change from v%s to v%s took no backup of %s", rec.From, rec.To, site))
	}
	return bk, nil
}

// RestoreFromVersionChange restores site from the backup the recorded
// Frappe version change took, with the site_config.json it saved, and
// takes the site off the sites awaiting restore.
func RestoreFromVersionChange(ctx context.Context, r run.Runner, b Bench, site string, opts ApplyOptions) error {
	st, err := state.Load(b.Project.Root)
	if err != nil {
		return err
	}
	bk, err := VersionChangeBackup(st, site)
	if err != nil {
		return err
	}
	if err = RestoreSite(ctx, r, b, site, bk, true, opts); err != nil {
		return err
	}
	return state.Update(b.Project.Root, func(st *state.State) error {
		if rec := st.VersionChange; rec != nil {
			rec.AwaitingRestore = slices.DeleteFunc(rec.AwaitingRestore, func(n string) bool { return n == site })
			if len(rec.AwaitingRestore) == 0 {
				rec.AwaitingRestore = nil
			}
		}
		return nil
	})
}
