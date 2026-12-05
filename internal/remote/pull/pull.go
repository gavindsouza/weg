/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package pull

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/history"
	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

// PullOptions holds the pull command's flags. Events receives the pull's
// progress, and Runner starts git.
type PullOptions struct {
	DryRun    bool
	Message   string
	NoHistory bool
	Events    Sink
	Runner    run.Runner
}

// DryRun is what a dry-run pull would change: the entities it would write
// and the files it would remove.
type DryRun struct {
	Entities []remote.Entity
	Removals []history.Removal
}

// Pull fetches the remote site's changes into the export in the current
// directory and commits them. With opts.DryRun it changes nothing and
// returns what it would change; otherwise the returned DryRun is nil.
func Pull(ctx context.Context, opts PullOptions) (*DryRun, error) {
	e := newEngine(opts.Events)
	e.git = gitx.New(opts.Runner)
	// Check if we're in a remote site directory
	if !remote.IsRemoteSite(".") {
		return nil, errs.Usage(errs.CodeNoProject, `remote clone ".weg/site.toml" not found`)
	}

	// Load config and credentials
	config, err := remote.LoadSiteConfig(".")
	if err != nil {
		return nil, errs.Failure(errs.CodeConfig, "failed to read site.toml", err)
	}

	creds, err := remote.LoadCredentials(".")
	if err != nil {
		return nil, errs.Failure(errs.CodeConfig, "failed to read credentials", err)
	}

	// Connect
	e.note("Connecting to %s...\n", config.Site.URL)
	client := remote.NewClientFromConfig(config, creds)
	if err := client.Ping(ctx); err != nil {
		return nil, fmt.Errorf("failed to connect: %w", err)
	}
	e.step("Connected")

	// Fetch entities. The sync time is taken before the fetch, so a site
	// change made while it runs is picked up again by the next pull rather
	// than missed; Versions newer than it are left to the next pull too.
	e.step("Fetching customizations...")
	syncedAt := time.Now()
	fetcher := history.NewFetcher(client, config)
	result, err := fetcher.FetchAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch: %w", err)
	}

	if opts.DryRun {
		committed, err := export.ReadCommittedFiles(ctx, e.git, ".")
		if err != nil {
			return nil, err
		}
		plan := e.planStaleExport(ctx, committed, result, fetcher, readLocalState(ctx, e.git, "."), nil)
		return &DryRun{Entities: result.Entities, Removals: plan.Removals}, nil
	}

	// A custom commit message only makes sense for a single snapshot commit.
	startHead, clean := e.git.Head(ctx, "."), exportClean(ctx, e.git, ".")
	snapshotOnly := opts.NoHistory || opts.Message != ""
	if snapshotOnly {
		err = e.pullSnapshot(ctx, config, fetcher, result, syncedAt, opts.Message)
	} else {
		err = e.pullWithHistory(ctx, config, fetcher, result, syncedAt)
	}
	// The commits are made by now, interrupted or not, so the baseline
	// follows them even after a Ctrl-C.
	e.advancePushBaseline(context.WithoutCancel(ctx), ".", startHead, clean)
	return nil, err
}

// exportClean reports whether the export has no uncommitted changes.
func exportClean(ctx context.Context, git gitx.Git, dir string) bool {
	out, err := git.Output(ctx, dir, "status", "--porcelain", "--", ".")
	return err == nil && len(out) == 0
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
	path := filepath.Join(dir, ".weg", "last_push_commit")
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if clean && strings.TrimSpace(string(data)) == startHead {
		if err := os.WriteFile(path, []byte(head), 0o644); err != nil {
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
		e.warn("This pull removed %d files the site no longer has, but local changes are unpushed, so 'weg remote push' will list them as deletions; skip those when it asks:", len(removed))
		for _, p := range removed {
			e.warn("  - %s", p)
		}
	}
}

// pullSnapshot writes the current entity state and records it as a single git
// commit (the --no-history path, and the pre-history default behavior). An
// empty message commits with one naming the site and the time.
func (e *engine) pullSnapshot(ctx context.Context, config *remote.SiteConfig, fetcher *history.Fetcher, result *remote.FetchResult, syncedAt time.Time, message string) error {
	local := readLocalState(ctx, e.git, ".")
	committed, err := export.ReadCommittedFiles(ctx, e.git, ".")
	if err != nil {
		return err
	}
	// Drop only what the site confirms is gone, so a snapshot converges too;
	// rows the site still has are kept in their files.
	plan := e.planStaleExport(ctx, committed, result, fetcher, local, nil)
	// Write entities
	e.note("Updating %d entities...\n", len(result.Entities))
	for _, entity := range result.Entities {
		if err := export.WriteEntity(".", entity); err != nil {
			e.fail("Failed to write %s: %v", entity.Name, err)
		}
	}
	if err := e.removeExportFiles(ctx, ".", plan.Removals, nil); err != nil {
		return err
	}

	// Keep the workspace in step with the freshly-written JSONs
	e.refreshWorkspace(".")

	// Update config
	config.Sync.LastSync = syncedAt
	if err := config.Save("."); err != nil {
		return errs.Failure(errs.CodeConfig, "failed to write site.toml", err)
	}

	// Check for changes and commit. Only the export is staged: in a
	// subdirectory (weg -C), the rest of the repository is not the site's.
	statusOutput, _ := e.git.Output(ctx, ".", "status", "--porcelain", "--", ".")
	if len(statusOutput) == 0 {
		e.step("Already up to date")
		return nil
	}

	if err := e.git.Run(ctx, ".", "add", "-A", "--", "."); err != nil {
		return fmt.Errorf("failed to stage changes: %w", err)
	}

	commitMsg := message
	if commitMsg == "" {
		commitMsg = fmt.Sprintf("Pull from %s at %s",
			config.Site.URL, time.Now().Format("2006-01-02 15:04"))
	}
	if err := e.git.Commit(ctx, ".", commitMsg, "."); err != nil {
		return err
	}

	e.step("Changes committed")
	return nil
}

// pullWithHistory replays Version records created since last_sync as individual
// authored commits, starting each document from its committed file, then
// reconciles the current state into a final snapshot commit. last_sync is
// written only right before that commit (and lands in it), so a failed pull
// re-fetches the same window on the next run.
func (e *engine) pullWithHistory(ctx context.Context, config *remote.SiteConfig, fetcher *history.Fetcher, result *remote.FetchResult, syncedAt time.Time) error {
	return e.reconstructHistory(ctx, historyRun{
		dir:           ".",
		siteURL:       config.Site.URL,
		frappeVersion: config.Site.Frappe.Version,
		modulesFile:   "modules.txt",
		fetcher:       fetcher,
		result:        result,
		since:         config.Sync.LastSync,
		until:         syncedAt,
		fromCommitted: true,
		recordSync: func() (func(), error) {
			prev := config.Sync.LastSync
			config.Sync.LastSync = syncedAt
			if err := config.Save("."); err != nil {
				config.Sync.LastSync = prev
				return nil, errs.Failure(errs.CodeConfig, "failed to write site.toml", err)
			}
			return func() {
				config.Sync.LastSync = prev
				if err := config.Save("."); err != nil {
					e.warn("Could not restore last_sync in site.toml: %v", err)
				}
			}, nil
		},
	})
}
