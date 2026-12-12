package env

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
)

// versionChange returns the change from st's Frappe major to the one b's
// weg.toml asks for, with its steps in ADR 0014's order. Steps a previous
// run of the same change recorded as done are left out.
func versionChange(b Bench, st *state.State, to string) *VersionChange {
	vc := &VersionChange{From: st.Frappe, To: to, Steps: []Step{}}
	var done []string
	if rec := st.VersionChange; rec != nil && rec.From == vc.From && rec.To == vc.To {
		done = rec.Done
	}
	add := func(kind Kind, target, reason string) {
		s := Step{ID: string(kind), Kind: kind, Target: target, Reason: reason}
		if target != "" {
			s.ID += ":" + target
		}
		if !slices.Contains(done, s.ID) {
			vc.Steps = append(vc.Steps, s)
		}
	}
	sites := diskSites(b)
	add(KindStopAppServices, "", "web, workers, scheduler and socketio stop; MariaDB and Redis stay up")
	for _, site := range sites {
		add(KindBackup, site, "a backup with files into .weg/backups/"+site+"/ before anything changes")
	}
	for _, app := range b.included() {
		if b.linkTarget(app) == "" {
			add(KindSwitch, app, "apps/"+app+" moves to "+versionBranch(b, app))
		}
	}
	add(KindPythonEnv, "", fmt.Sprintf("env/ is rebuilt for Python %s and every app installed again", b.Profile.Python))
	for _, app := range b.included() {
		if b.linkTarget(app) == "" || exists(filepath.Join(b.appDir(app), "package.json")) {
			add(KindNode, app, fmt.Sprintf("Node packages installed again with Node %s", b.Profile.Node))
		}
	}
	add(KindBuild, "", "assets built again for the new code")
	add(KindCheckServices, "", "MariaDB and Redis must be up for migrate")
	for _, site := range sites {
		add(KindMigrate, site, "Frappe's migrate moves the site's data to v"+to)
	}
	add(KindStart, "", "app services start and every site must answer ping")
	return vc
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
