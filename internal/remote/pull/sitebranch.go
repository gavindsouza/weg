/*
Copyright © 2025 Gavin <me@gavv.in>

The export's site branch: where a clone or pull records what the site says,
and how it reaches the branch the user works on.
*/

package pull

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/remote/sitebranch"
)

// siteRef is the export's site branch as a clone or pull starts from it.
type siteRef = sitebranch.Ref

// newSiteRef names the site branch of the export at dir for config.
func (e *engine) newSiteRef(ctx context.Context, dir string, config *remote.SiteConfig) (siteRef, error) {
	return sitebranch.Name(ctx, e.git, dir, config)
}

// openSiteRef finds where a pull's replay starts: the site branch's tip.
func (e *engine) openSiteRef(ctx context.Context, dir string, config *remote.SiteConfig) (siteRef, error) {
	return sitebranch.Open(ctx, e.git, dir, config, "pull")
}

// writer returns a fast-import replay onto the site branch from its start.
func (e *engine) writer(dir string, s siteRef) *gitx.FastImport {
	return e.git.FastImportRef(dir, s.Ref, s.Start, s.Exists)
}

// siteState is the site's current state as one commit records it: every
// entity file and its sibling files, modules.txt, site.toml with the sync
// time as last_sync and .weg/.gitignore, with the files the site no longer
// has removed, siblings included. It is built from the fetch alone, so
// nothing else in the working tree enters it.
type siteState struct {
	entities []remote.Entity
	secrets  map[remote.EntityType]remote.Secrets // the Password fields each type's export leaves out
	config   *remote.SiteConfig
	until    time.Time
	removed  []string
	clone    bool // an empty clone still records an empty modules.txt
	// startModules is modules.txt at the site branch's start: its modules
	// outside [scope] stay listed, as their files stay.
	startModules []byte
}

// startState is the export at the site branch's start, which a pull plans
// against and builds on: its documents and their sibling files (path ->
// content), its modules.txt, and whether the [scope] of its site.toml is
// another than the one the pull runs with.
type startState struct {
	docs         map[string][]byte
	modules      []byte
	scopeChanged bool
}

// readStartState reads the export at dir as the site branch's start holds
// it, for a pull with config.
func (e *engine) readStartState(
	ctx context.Context, dir string, s siteRef, config *remote.SiteConfig,
) (startState, error) {
	docs, err := export.ReadCommittedFilesAt(ctx, e.git, dir, s.Start)
	if err != nil {
		return startState{}, err
	}
	files, err := export.ReadCommittedPathsAt(ctx, e.git, dir, s.Start, export.ModulesFile, export.SiteFile)
	if err != nil {
		return startState{}, err
	}
	st := startState{docs: docs, modules: files[export.ModulesFile]}
	// A start without a site.toml that parses has no known scope.
	st.scopeChanged = true
	if data, ok := files[export.SiteFile]; ok {
		if was, decodeErr := remote.DecodeSiteConfig(data); decodeErr == nil {
			st.scopeChanged = !sameScope(was.Scope.Modules, config.Scope.Modules)
		}
	}
	return st, nil
}

// sameScope reports whether two [scope] module lists name the same
// modules.
func sameScope(a, b []string) bool {
	set := func(modules []string) []string {
		out := make([]string, 0, len(modules))
		for _, m := range modules {
			out = append(out, export.Segment(m))
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	return slices.Equal(set(a), set(b))
}

// outsideScope reports whether module lies outside config's [scope]
// modules; without a scope none does.
func outsideScope(config *remote.SiteConfig, module string) bool {
	if len(config.Scope.Modules) == 0 {
		return false
	}
	for _, m := range config.Scope.Modules {
		if export.Segment(m) == export.Segment(module) {
			return false
		}
	}
	return true
}

// commit returns the site-state commit with author ("" for the configured
// one) and message.
func (s siteState) commit(author, msg string) (gitx.ReplayCommit, error) {
	rc := gitx.ReplayCommit{Author: author, Message: msg, Label: "the site's current state"}
	for _, p := range s.removed {
		if err := export.CheckExportPath(p); err != nil {
			return rc, err
		}
	}
	rc.Removed = withSiblings(s.removed)
	mods := make(map[string]bool)
	for _, ent := range s.entities {
		if err := export.CheckExportPath(ent.FilePath); err != nil {
			return rc, fmt.Errorf("failed to write %s: %w", ent.Name, err)
		}
		writes, empty, err := export.EntityFiles(ent.Type, ent.FilePath, ent.Data, s.secrets[ent.Type])
		if err != nil {
			return rc, fmt.Errorf("failed to write %s: %w", ent.Name, err)
		}
		rc.Writes = append(rc.Writes, writes...)
		rc.Removed = append(rc.Removed, empty...)
		mods[ent.Module] = true
	}
	for line := range strings.Lines(string(s.startModules)) {
		if m := strings.TrimSpace(line); m != "" && outsideScope(s.config, m) {
			mods[m] = true
		}
	}
	switch {
	case len(s.entities) > 0:
		rc.Writes = append(rc.Writes,
			gitx.FileWrite{Path: export.ModulesFile, Mode: gitx.ModeFile, Data: export.ModulesBytes(mods)})
	case s.clone:
		rc.Writes = append(rc.Writes, gitx.FileWrite{Path: export.ModulesFile, Mode: gitx.ModeFile})
	}
	config := *s.config
	config.Sync.LastSync = s.until
	data, err := config.Encode()
	if err != nil {
		return rc, err
	}
	rc.State = []gitx.FileWrite{
		{Path: export.SiteFile, Mode: gitx.ModeFile, Data: data},
		{Path: export.StateIgnoreFile, Mode: gitx.ModeFile, Data: []byte(export.StateIgnore)},
	}
	return rc, nil
}

// land ends the replay on the site branch and brings it into the working
// branch of the export at dir. A stream fast-import fails keeps nothing,
// and a pull that would change a file with uncommitted changes is refused
// before anything changes. Otherwise the site branch moves to the replayed
// tip and is merged in: on a clone's unborn branch as a fast-forward, else
// as git merge would, so committed local work survives and a conflict stops
// the pull with the site branch moved, as after a git fetch. Then an old
// export's push baseline file and the version cache go.
func (e *engine) land(ctx context.Context, dir string, s siteRef, w replayWriter, clone bool) error {
	tip, err := w.End(ctx)
	if err != nil {
		return fmt.Errorf("fast-import failed after streaming %d commits; none were kept: %w", w.Made(), err)
	}
	if tip == "" {
		return nil
	}
	if !clone {
		if err := sitebranch.RefuseDirty(ctx, e.git, dir, tip, "pull"); err != nil {
			if discardErr := w.Discard(ctx); discardErr != nil {
				e.warn("Could not drop the replay's scratch ref: %v", discardErr)
			}
			return err
		}
	}
	if err := w.Publish(ctx); err != nil {
		return err
	}
	if err := sitebranch.Merge(ctx, e.git, dir, s); err != nil {
		return err
	}
	// The site branch exists now, so an old export's push baseline file
	// has done its one job.
	if err := export.RemovePushBaseline(dir); err != nil {
		e.warn("Could not remove %s, which the site branch replaces: %v", export.PushBaselineFile, err)
	}
	// One left behind only takes disk space, and the next run replaces it.
	_ = export.RemoveCache(dir)
	return nil
}
