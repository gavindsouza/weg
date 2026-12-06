/*
Copyright © 2025 Gavin <me@gavv.in>
*/

package pull

import (
	"context"
	"fmt"
	"time"

	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/project"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/history"
	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

// PullOptions holds the pull command's flags. Events receives the pull's
// progress, and Runner starts git. Creds resolves the export's credentials;
// nil means creds.Default, whose notice becomes a warning.
type PullOptions struct {
	DryRun    bool
	Message   string
	NoHistory bool
	Events    Sink
	Runner    run.Runner
	Creds     *creds.Manager
}

// DryRun is what a dry-run pull would change: the entities it would write
// and the files it would remove.
type DryRun struct {
	Entities []remote.Entity
	Removals []history.Removal
}

// Pull fetches the remote site's changes into the export in the current
// directory: it records them on the export's site branch and merges that
// into the working branch. With opts.DryRun it changes nothing and returns
// what it would change; otherwise the returned DryRun is nil.
func Pull(ctx context.Context, opts PullOptions) (*DryRun, error) {
	e := newEngine(opts.Events)
	e.git = gitx.New(opts.Runner)
	ex, err := loadExport(ctx, e.credentials(opts.Creds))
	if err != nil {
		return nil, err
	}
	site, err := e.openSiteRef(ctx, ex.dir, ex.config)
	if err != nil {
		return nil, err
	}
	client, err := e.connectExport(ctx, ex.config, ex.cred)
	if err != nil {
		return nil, err
	}
	if err = checkScope(ctx, client, ex.config.Site.URL, ex.config.Scope.Modules, errs.Refused); err != nil {
		return nil, err
	}
	f, err := e.fetchSite(ctx, client, ex.config)
	if err != nil {
		return nil, err
	}
	if opts.DryRun {
		return e.dryRun(ctx, ex.dir, site, f)
	}
	return nil, e.apply(ctx, opts, ex.dir, ex.config, site, f)
}

// loadedExport is the export a pull works on: its root, relative to the
// current directory ("." at the root), its site.toml and its credentials.
type loadedExport struct {
	dir    string
	config *remote.SiteConfig
	cred   creds.Credential
}

// loadExport finds the export at or above the current directory and reads
// its site.toml and its site's credentials: from the environment, the
// export's own file, then the store the credentials file records for the
// site's host.
func loadExport(ctx context.Context, m *creds.Manager) (loadedExport, error) {
	p, err := project.Find(".", project.Export)
	if err != nil {
		return loadedExport{}, err
	}
	dir, err := p.RelFrom(".")
	if err != nil {
		return loadedExport{}, err
	}
	config, err := remote.LoadSiteConfig(dir)
	if err != nil {
		return loadedExport{}, errs.Failure(errs.CodeConfig, "failed to read site.toml", err)
	}
	cred, err := m.Lookup(ctx, creds.Request{Host: remote.ExtractHost(config.Site.URL), ExportDir: dir})
	if err != nil {
		return loadedExport{}, err
	}
	return loadedExport{dir: dir, config: config, cred: cred}, nil
}

// connectExport checks that the export's site answers with its credentials.
func (e *engine) connectExport(
	ctx context.Context, config *remote.SiteConfig, cred creds.Credential,
) (*remote.Client, error) {
	e.note("Connecting to %s...\n", config.Site.URL)
	client := remote.NewClient(config.Site.URL, cred.Key, cred.Secret.Reveal())
	if err := client.Ping(ctx); err != nil {
		return nil, remote.Classify("connect", err)
	}
	e.step("Connected")
	return client, nil
}

// fetched is the site's current state as a pull fetched it: the site's
// time zone and the time, by the site's clock, the window of changes it
// takes in ends at.
type fetched struct {
	fetcher  *history.Fetcher
	result   *remote.FetchResult
	location *time.Location
	syncedAt time.Time
}

// fetchSite fetches the site's current entities. The window's end is taken
// from the site before the fetch, so a site change made while it runs is
// picked up again by the next pull rather than missed; Versions newer than
// it are left to the next pull too.
func (e *engine) fetchSite(ctx context.Context, client *remote.Client, config *remote.SiteConfig) (*fetched, error) {
	e.step("Fetching customizations...")
	f := &fetched{fetcher: history.NewFetcher(client, config)}
	loc, known, err := e.siteLocation(ctx, f.fetcher, config.Sync.LastSync)
	if err != nil {
		return nil, err
	}
	f.location = loc
	if f.syncedAt, err = e.windowEnd(ctx, f.fetcher, config.Sync.LastSync, loc, known); err != nil {
		return nil, err
	}
	result, err := f.fetcher.FetchAll(ctx)
	if err != nil {
		return nil, remote.Classify("fetch", err)
	}
	e.reportDeletedDuringFetch(result)
	f.result = result
	return f, nil
}

// siteLocation resolves the site's time zone, and reports whether it is
// known. Version.creation is naive site-local time, so the window and the
// commit dates need the true offset. A clone replays everything, so a wrong
// zone only shifts commit dates: it warns and goes on in UTC. A pull's
// window would start hours off, replaying Versions the last pull covered
// (false reverts, duplicates) or skipping some: with a known since it stops
// before fetching anything, leaving the export and last_sync untouched.
func (e *engine) siteLocation(
	ctx context.Context, fetcher *history.Fetcher, since time.Time,
) (*time.Location, bool, error) {
	loc, err := fetcher.SiteLocation(ctx)
	switch {
	case err != nil && !since.IsZero():
		return nil, false, errs.Failure(errs.CodeFailure, "pull failed: cannot place last_sync in site time, "+
			"so the version window is unknown; nothing was replayed and last_sync is unchanged", err)
	case err != nil:
		e.warn("%v; treating site times as UTC, so commit dates may be off by the site's UTC offset", err)
		return loc, false, nil
	}
	e.step("Site time zone: %s", loc)
	return loc, true, nil
}

// windowEnd returns where the window of changes after since ends, by the
// site's clock, never this machine's. Without the site's time zone a
// Version's creation cannot be placed, so the window ends at the site's
// time instead.
func (e *engine) windowEnd(
	ctx context.Context, fetcher *history.Fetcher, since time.Time, loc *time.Location, zoneKnown bool,
) (time.Time, error) {
	var until time.Time
	var err error
	if zoneKnown {
		until, err = fetcher.WindowEnd(ctx, history.HistoryWindow{Since: since, Location: loc})
	} else {
		until, err = fetcher.Client.ServerTime(ctx)
	}
	if err != nil {
		return time.Time{}, remote.Classify("read the site's time", err)
	}
	return until, nil
}

// dryRun plans what a pull would write and remove, changing nothing.
func (e *engine) dryRun(ctx context.Context, dir string, site siteRef, f *fetched) (*DryRun, error) {
	committed, err := export.ReadCommittedFilesAt(ctx, e.git, dir, site.start)
	if err != nil {
		return nil, err
	}
	plan := e.planStaleExport(ctx, committed, f.result, f.fetcher, readLocalState(ctx, e.git, dir, site), nil)
	return &DryRun{Entities: f.result.Entities, Removals: plan.Removals}, nil
}

// apply records what the pull fetched on the site branch, as one snapshot
// commit or replayed from the version history, and merges it in.
func (e *engine) apply(
	ctx context.Context, opts PullOptions, dir string, config *remote.SiteConfig, site siteRef, f *fetched,
) error {
	// A custom commit message only makes sense for a single snapshot commit.
	if opts.NoHistory || opts.Message != "" {
		return e.pullSnapshot(ctx, dir, config, site, f, opts.Message)
	}
	return e.reconstructHistory(ctx, historyRun{
		dir:           dir,
		siteURL:       config.Site.URL,
		frappeVersion: config.Site.Frappe.Version,
		config:        config,
		site:          site,
		fetcher:       f.fetcher,
		result:        f.result,
		location:      f.location,
		since:         config.Sync.LastSync,
		until:         f.syncedAt,
		fromCommitted: true,
	})
}

// pullSnapshot records the site's current state as a single commit on the
// site branch and merges it in (the --no-history path, and the one a
// custom message takes). An empty message commits with one naming the site
// and the window's end, by the site's clock.
func (e *engine) pullSnapshot(
	ctx context.Context, dir string, config *remote.SiteConfig, site siteRef, f *fetched, message string,
) error {
	committed, err := export.ReadCommittedFilesAt(ctx, e.git, dir, site.start)
	if err != nil {
		return err
	}
	// Drop only what the site confirms is gone, so a snapshot converges too;
	// rows the site still has are kept in their files.
	plan := e.planStaleExport(ctx, committed, f.result, f.fetcher, readLocalState(ctx, e.git, dir, site), nil)
	state := siteState{entities: f.result.Entities, config: config, until: f.syncedAt}
	var removals []history.Removal
	for _, rm := range plan.Removals {
		if _, there := committed[rm.Path]; there {
			removals = append(removals, rm)
			state.removed = append(state.removed, rm.Path)
		}
	}
	e.note("Updating %d entities...\n", len(f.result.Entities))
	if message == "" {
		message = fmt.Sprintf("Pull from %s at %s", config.Site.URL, f.syncedAt.Format("2006-01-02 15:04"))
	}
	made, err := e.commitSnapshot(ctx, dir, site, state, message, false)
	if err != nil {
		return err
	}
	e.reportRemovals(removals)
	// Keep the workspace in step with the merged JSONs.
	e.refreshWorkspace(dir)
	if !made {
		e.step("Already up to date")
		return nil
	}
	e.step("Changes committed")
	return nil
}
