/*
Copyright © 2025 Gavin <me@gavv.in>
*/

package pull

import (
	"context"
	"fmt"
	"strings"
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

// fetched is the site's current state as a pull fetched it.
type fetched struct {
	fetcher  *history.Fetcher
	result   *remote.FetchResult
	syncedAt time.Time
}

// fetchSite fetches the site's current entities. The sync time is taken
// before the fetch, so a site change made while it runs is picked up again
// by the next pull rather than missed; Versions newer than it are left to
// the next pull too.
func (e *engine) fetchSite(ctx context.Context, client *remote.Client, config *remote.SiteConfig) (*fetched, error) {
	e.step("Fetching customizations...")
	f := &fetched{syncedAt: time.Now(), fetcher: history.NewFetcher(client, config)}
	result, err := f.fetcher.FetchAll(ctx)
	if err != nil {
		return nil, remote.Classify("fetch", err)
	}
	f.result = result
	return f, nil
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
		since:         config.Sync.LastSync,
		until:         f.syncedAt,
		fromCommitted: true,
	})
}

// pullSnapshot records the site's current state as a single commit on the
// site branch and merges it in (the --no-history path, and the one a
// custom message takes). An empty message commits with one naming the site
// and the time.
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
		message = fmt.Sprintf("Pull from %s at %s", config.Site.URL, time.Now().Format("2006-01-02 15:04"))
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

// advancePushBaseline moves the push baseline (.weg/last_push_commit) over
// the commits a pull made, when it pointed at the commit the pull started
// from and the export had no uncommitted changes (which the pull's final
// commit would have taken in): those commits then hold only site state, and
// a push must not send them back, least of all a removed file as a deletion
// of the document on the site. Otherwise it stays, and any file the pull
// removed is named, since the next push lists it as a deletion.
func (e *engine) advancePushBaseline(ctx context.Context, dir, startHead string, clean bool) {
	head := e.git.Head(ctx, dir)
	if startHead == "" || head == "" || head == startHead {
		return
	}
	base, ok := export.ReadPushBaseline(dir)
	if !ok {
		return
	}
	if clean && base == startHead {
		if err := export.WritePushBaseline(dir, head); err != nil {
			e.warn("Could not update the push baseline: %v", err)
		}
		return
	}
	out, err := e.git.DiffNameOnly(ctx, dir, "D", startHead, head)
	if err != nil {
		return
	}
	var removed []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			removed = append(removed, p)
		}
	}
	if len(removed) > 0 {
		e.warn("This pull removed %d files the site no longer has, but local changes are unpushed, "+
			"so 'weg remote push' will list them as deletions; skip those when it asks:", len(removed))
		for _, p := range removed {
			e.warn("  - %s", p)
		}
	}
}
