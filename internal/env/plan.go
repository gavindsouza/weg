package env

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Kind names what a step does.
type Kind string

// The step kinds, in the order Compute plans them.
const (
	KindLayout        Kind = "layout"
	KindDevbox        Kind = "devbox"
	KindServiceConfig Kind = "service-config"
	KindCompose       Kind = "compose"
	KindCommonConfig  Kind = "common-config"
	KindFetchApp      Kind = "fetch-app"
	KindSwitchApp     Kind = "switch-app"
	// KindUpdateApp is planned only by ComputeUpdate.
	KindUpdateApp     Kind = "update-app"
	KindAppsTxt       Kind = "apps-txt"
	KindPythonEnv     Kind = "python-env"
	KindPythonInstall Kind = "python-install"
	KindNodeInstall   Kind = "node-install"
	KindBuild         Kind = "build"
	KindStartDB       Kind = "start-db"
	// KindMigrate is planned only by ComputeUpdate, for a site that exists
	// when an app's code moves.
	KindMigrate     Kind = "migrate"
	KindNewSite     Kind = "new-site"
	KindSiteConfig  Kind = "site-config"
	KindInstallApps Kind = "install-apps"
)

// The steps of a Frappe version change, in ADR 0014's order. It also runs
// python-env, build and migrate, which keep their kinds above.
const (
	KindStopAppServices Kind = "stop-app-services"
	KindBackup          Kind = "backup"
	KindSwitch          Kind = "switch"
	KindNode            Kind = "node"
	KindCheckServices   Kind = "check-services"
	KindStart           Kind = "start"
)

// The steps of going back to the Frappe major a completed change came
// from. It also runs python-env, node, build and start.
const (
	KindSwitchBack       Kind = "switch-back"
	KindRemoveFlowServer Kind = "remove-flow-server"
	KindAwaitRestore     Kind = "await-restore"
)

// needsDB reports whether a step of kind k talks to the database, so the
// database must be running before it.
func (k Kind) needsDB() bool {
	switch k {
	case KindNewSite, KindInstallApps, KindMigrate, KindBackup:
		return true
	case KindLayout, KindDevbox, KindServiceConfig, KindCompose, KindCommonConfig,
		KindFetchApp, KindSwitchApp, KindUpdateApp, KindAppsTxt, KindPythonEnv, KindPythonInstall,
		KindNodeInstall, KindBuild, KindStartDB, KindSiteConfig,
		KindStopAppServices, KindSwitch, KindNode, KindCheckServices, KindStart,
		KindSwitchBack, KindRemoveFlowServer, KindAwaitRestore:
		return false
	}
	return false
}

// Step is one thing sync would do, and why.
type Step struct {
	// ID is unique in a plan: the kind, then ":" and the target when the
	// kind runs once per app or site.
	ID   string `json:"id"`
	Kind Kind   `json:"kind"`
	// Target is the app or site the step acts on, if any.
	Target string `json:"target,omitempty"`
	// Ref is where a fetch-app, switch-app or update-app step takes the
	// app: a branch, or the directory a path app links to.
	Ref    string `json:"ref,omitempty"`
	Reason string `json:"reason"`
}

// KeptKind names what a kept entry is.
type KeptKind string

// The kinds of kept entries.
const (
	KeptSite    KeptKind = "site"
	KeptApp     KeptKind = "app"
	KeptSiteApp KeptKind = "site-app"
)

// Kept is something weg created that weg.toml no longer lists. Sync never
// drops it; Command is the explicit command that does.
type Kept struct {
	Kind KeptKind `json:"kind"`
	Name string   `json:"name"`
	// Site is the site a site-app entry is installed on.
	Site    string `json:"site,omitempty"`
	Command string `json:"command"`
}

// VersionChange is a change of the bench's Frappe major.
type VersionChange struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Back is set when To is lower than From: going back to the major a
	// completed change came from.
	Back bool `json:"back,omitempty"`
	// Restoring is set once going back has put the old code and
	// environment in place and left the sites to weg site restore.
	Restoring bool `json:"restoring,omitempty"`
	// AwaitingRestore names the sites still to be restored; while any is
	// left, sync refuses to go on.
	AwaitingRestore []string `json:"awaiting_restore,omitempty"`
	// Steps are the change's steps still to run, in order: those a
	// previous run of the same change recorded as done are left out.
	Steps []Step `json:"steps"`
}

// Plan is what sync would do to a bench.
type Plan struct {
	// Bench is the bench directory.
	Bench string `json:"bench"`
	// Frappe is the Frappe major weg.toml asks for.
	Frappe string `json:"frappe"`
	Steps  []Step `json:"steps"`
	Kept   []Kept `json:"kept"`
	// VersionChange is set when the bench was built for another Frappe
	// major; the plan then holds no ordinary steps.
	VersionChange *VersionChange `json:"version_change"`
}

// Empty reports whether sync has nothing to do. Kept entries do not count:
// they stay until their command runs.
func (p Plan) Empty() bool {
	return len(p.Steps) == 0 && p.VersionChange == nil
}

// MarshalJSON encodes the plan with steps and kept as arrays, never null.
func (p Plan) MarshalJSON() ([]byte, error) {
	type plain Plan
	q := plain(p)
	if q.Steps == nil {
		q.Steps = []Step{}
	}
	if q.Kept == nil {
		q.Kept = []Kept{}
	}
	if vc := q.VersionChange; vc != nil && vc.Steps == nil {
		withSteps := *vc
		withSteps.Steps = []Step{}
		q.VersionChange = &withSteps
	}
	data, err := json.Marshal(q)
	if err != nil {
		return nil, fmt.Errorf("encode the plan: %w", err)
	}
	return data, nil
}

// RenderText writes the plan for a person: the apps to fetch, the sites to
// create, the other steps numbered with their reasons, and what sync keeps.
// A plan with nothing in it writes nothing.
func (p Plan) RenderText(w io.Writer, _ bool) error {
	var sections []string
	if vc := p.VersionChange; vc != nil {
		var steps strings.Builder
		for i, s := range vc.Steps {
			fmt.Fprintf(&steps, "  %d. %s: %s\n", i+1, stepName(s), s.Reason)
		}
		for _, site := range vc.AwaitingRestore {
			fmt.Fprintf(&steps, "  ! %s awaits: %s\n", site, RestoreCommand(site))
		}
		heading := "Frappe version change %s -> %s:\n%s"
		if vc.Back {
			heading = "Frappe version change %s -> %s (going back):\n%s"
		}
		sections = append(sections, fmt.Sprintf(heading, vc.From, vc.To, steps.String()))
	}
	var apps, sites, steps strings.Builder
	n := 0
	for _, s := range p.Steps {
		if s.Kind == KindFetchApp {
			fmt.Fprintf(&apps, "  + %s (%s)\n", s.Target, refText(s.Ref))
			continue
		}
		if s.Kind == KindNewSite {
			fmt.Fprintf(&sites, "  + %s\n", s.Target)
			continue
		}
		n++
		fmt.Fprintf(&steps, "  %d. %s: %s\n", n, stepName(s), s.Reason)
	}
	sections = appendSection(sections, "Apps to install:", apps.String())
	sections = appendSection(sections, "Sites to create:", sites.String())
	sections = appendSection(sections, "Steps:", steps.String())
	var kept strings.Builder
	for _, k := range p.Kept {
		fmt.Fprintf(&kept, "  ! %s: %s\n", keptName(k), k.Command)
	}
	sections = appendSection(sections, "Kept (sync never drops these):", kept.String())
	if len(sections) == 0 {
		return nil
	}
	if _, err := io.WriteString(w, strings.Join(sections, "\n")); err != nil {
		return fmt.Errorf("write the plan: %w", err)
	}
	return nil
}

func appendSection(sections []string, heading, body string) []string {
	if body == "" {
		return sections
	}
	return append(sections, heading+"\n"+body)
}

func refText(ref string) string {
	if ref == "" {
		return "default branch"
	}
	return ref
}

func stepName(s Step) string {
	if s.Target == "" {
		return string(s.Kind)
	}
	return string(s.Kind) + " " + s.Target
}

func keptName(k Kept) string {
	if k.Kind == KeptSiteApp {
		return k.Name + " on " + k.Site
	}
	return k.Name
}
