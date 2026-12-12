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
	"github.com/gavindsouza/weg/internal/run"
)

// versionChange returns the change from st's Frappe major to the one b's
// weg.toml asks for, with its steps in ADR 0014's order. Steps a previous
// run of the same change recorded as done are left out. A lower major is
// going back, which backChange plans.
func versionChange(b Bench, st *state.State, to string) *VersionChange {
	if goesBack(st.Frappe, to) {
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

// backChange plans going back from st's Frappe major to to, the major the
// completed change st records came from. Until the code and environment
// are back it plans those steps; once they are, the sites wait for weg
// site restore and the plan holds the build and the start. With no such
// record it plans nothing, and ApplyVersionChange refuses it.
func backChange(b Bench, st *state.State, to string) *VersionChange {
	vc := &VersionChange{From: st.Frappe, To: to, Back: true, Steps: []Step{}}
	rec := st.VersionChange
	if !undoes(rec, st.Frappe, to) {
		return vc
	}
	add := vc.adder(rec.Done)
	if slices.Contains(rec.Done, string(KindAwaitRestore)) {
		vc.Restoring, vc.AwaitingRestore = true, rec.AwaitingRestore
		add(KindBuild, "", "assets built again with the old code and Node")
		add(KindStart, "", "app services start, every site must answer ping, and the change's record is cleared")
		return vc
	}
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

// undoes reports whether rec is a completed change from to to from, the
// only change weg can go back from.
func undoes(rec *state.VersionChange, from, to string) bool {
	return rec != nil && rec.Completed && rec.From == to && rec.To == from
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
// stopped part way and weg.toml asks for a major, want, other than the one
// it was heading to: a change forward that has not completed, or going
// back once it has left the sites for restore. The code and the sites are
// then between two majors, and an ordinary sync or another change would
// run one major's code on data the other's migrate or restore wrote.
func checkUnfinished(st *state.State, want string) error {
	rec := st.VersionChange
	switch {
	case rec == nil:
		return nil
	case !rec.Completed && rec.To != want:
		names := slices.Sorted(maps.Keys(rec.Backups))
		dirs := make([]string, len(names))
		for i, site := range names {
			dirs[i] = site + ": " + rec.Backups[site].Dir
		}
		msg := fmt.Sprintf("the change from Frappe v%s to v%s stopped part way, after %s, and weg.toml now asks "+
			"for v%s; sync moves nothing, since sites may already be migrated to v%s. Set the version in weg.toml "+
			"back to %s and run weg sync --allow-version-change to finish the change; once it has finished, "+
			"going back to v%s restores every site from the change's backups (docs/version-change.md)",
			rec.From, rec.To, lastDone(rec), want, rec.To, rec.To, rec.From)
		if len(dirs) > 0 {
			msg += ":\n  " + strings.Join(dirs, "\n  ")
		}
		return errs.Refused(errs.CodeChangeUnfinished, msg).
			WithHint("set the Frappe version in weg.toml back to " + rec.To)
	case rec.Completed && slices.Contains(rec.Done, string(KindAwaitRestore)) && rec.From != want:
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

// CheckGoingBack refuses going back from st's Frappe major to the one b's
// weg.toml asks for unless weg can: st records a completed change from
// that major, and the change backed up every site on disk. Once going back
// has left sites awaiting restore, it refuses while any is left.
func CheckGoingBack(b Bench, st *state.State) error {
	to := strconv.Itoa(b.Profile.Major)
	rec := st.VersionChange
	if !undoes(rec, st.Frappe, to) {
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
	var missing []string
	for _, site := range diskSites(b) {
		if _, ok := rec.Backups[site]; !ok {
			missing = append(missing, site)
		}
	}
	if len(missing) > 0 {
		return errs.Refused(errs.CodeNoBackup, fmt.Sprintf(
			"the change from Frappe v%s took no backup of %s, so going back cannot restore it; nothing was changed",
			to, strings.Join(missing, ", ")))
	}
	return nil
}

// ApplyVersionChange carries out the Frappe version change that st and
// b's weg.toml call for, through r: from st's major to weg.toml's, in ADR
// 0014's order, or back to the major the completed change st records came
// from. Each step is idempotent and, once a change forward has run it, is
// appended to the change's done list in .weg/state.json, so a run that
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
	if st == nil || st.Frappe == "" || st.Frappe == to {
		return errs.Failure(errs.CodeFailure, "the bench is not changing its Frappe version", nil)
	}
	if err := checkUnfinished(st, to); err != nil {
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
	st, err := state.Load(b.Dir)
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
	return state.Update(b.Dir, func(st *state.State) error {
		if rec := st.VersionChange; rec != nil {
			rec.AwaitingRestore = slices.DeleteFunc(rec.AwaitingRestore, func(n string) bool { return n == site })
			if len(rec.AwaitingRestore) == 0 {
				rec.AwaitingRestore = nil
			}
		}
		return nil
	})
}
