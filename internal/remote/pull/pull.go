/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package pull

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	wegerrors "github.com/gavindsouza/weg/internal/errors"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/history"
	remote "github.com/gavindsouza/weg/internal/remote/site"
)

// PullOptions holds the pull command's flags.
type PullOptions struct {
	DryRun    bool
	Message   string
	NoHistory bool
}

// pullMessage is set by Pull for the snapshot commit, until phase 4 passes
// it to pullSnapshot as a parameter.
var pullMessage string

// Pull fetches the remote site's changes into the export in the current
// directory and commits them.
func Pull(ctx context.Context, opts PullOptions) error {
	pullMessage = opts.Message
	// Check if we're in a remote site directory
	if !remote.IsRemoteSite(".") {
		return wegerrors.NotFound("remote clone", ".weg/site.toml")
	}

	// Load config and credentials
	config, err := remote.LoadSiteConfig(".")
	if err != nil {
		return wegerrors.Config("site.toml", "read", err)
	}

	creds, err := remote.LoadCredentials(".")
	if err != nil {
		return wegerrors.Config("credentials", "read", err)
	}

	// Connect
	output.Infof("Connecting to %s...\n", config.Site.URL)
	client := remote.NewClientFromConfig(config, creds)
	if err := client.Ping(ctx); err != nil {
		return fmt.Errorf("failed to connect: %w", err)
	}
	output.Print("Connected")

	// Fetch entities. The sync time is taken before the fetch, so a site
	// change made while it runs is picked up again by the next pull rather
	// than missed; Versions newer than it are left to the next pull too.
	output.Print("Fetching customizations...")
	syncedAt := time.Now()
	fetcher := history.NewFetcher(client, config)
	result, err := fetcher.FetchAll(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch: %w", err)
	}

	if opts.DryRun {
		output.Printf("\nDry run - would update %d entities:", len(result.Entities))
		for _, e := range result.Entities {
			output.Printf("  %s: %s", e.Type, e.Name)
		}
		committed, err := readCommittedFiles(".")
		if err != nil {
			return err
		}
		plan := planStaleExport(ctx, committed, result, fetcher, readLocalState("."), nil)
		if len(plan.Removals) > 0 {
			output.Printf("\nWould remove %d files the site no longer has:", len(plan.Removals))
			for _, r := range plan.Removals {
				output.Printf("  - %s (%s)", r.Path, r.Reason)
			}
		}
		return nil
	}

	// A custom commit message only makes sense for a single snapshot commit.
	startHead, clean := gitx.Head("."), exportClean(".")
	snapshotOnly := opts.NoHistory || pullMessage != ""
	if snapshotOnly {
		err = pullSnapshot(ctx, config, fetcher, result, syncedAt)
	} else {
		err = pullWithHistory(ctx, config, fetcher, result, syncedAt)
	}
	advancePushBaseline(".", startHead, clean)
	return err
}

// exportClean reports whether the export has no uncommitted changes.
func exportClean(dir string) bool {
	out, err := gitx.Command(dir, "status", "--porcelain", "--", ".").Output()
	return err == nil && len(out) == 0
}

// advancePushBaseline moves the push baseline (.weg/last_push_commit) over
// the commits a pull made, when it pointed at the commit the pull started
// from and the export had no uncommitted changes (which the pull's final
// commit would have taken in): those commits then hold only site state, and
// a push must not send them back, least of all a removed file as a deletion
// of the document on the site. Otherwise it stays, and any file the pull
// removed is named, since the next push lists it as a deletion.
func advancePushBaseline(dir, startHead string, clean bool) {
	head := gitx.Head(dir)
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
			output.Warningf("Could not update the push baseline: %v", err)
		}
		return
	}
	out, err := gitx.Command(dir, "diff", "--name-only", "-z", "--relative", "--diff-filter=D", startHead, head, "--", ".").Output()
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
		output.Warningf("This pull removed %d files the site no longer has, but local changes are unpushed, so 'weg remote push' will list them as deletions; skip those when it asks:", len(removed))
		for _, p := range removed {
			output.Warningf("  - %s", p)
		}
	}
}

// pullSnapshot writes the current entity state and records it as a single git
// commit (the --no-history path, and the pre-history default behavior).
func pullSnapshot(ctx context.Context, config *remote.SiteConfig, fetcher *history.Fetcher, result *remote.FetchResult, syncedAt time.Time) error {
	local := readLocalState(".")
	committed, err := readCommittedFiles(".")
	if err != nil {
		return err
	}
	// Drop only what the site confirms is gone, so a snapshot converges too;
	// rows the site still has are kept in their files.
	plan := planStaleExport(ctx, committed, result, fetcher, local, nil)
	// Write entities
	output.Infof("Updating %d entities...\n", len(result.Entities))
	for _, entity := range result.Entities {
		if err := export.WriteEntity(".", entity); err != nil {
			output.Errorf("Failed to write %s: %v", entity.Name, err)
		}
	}
	if err := removeExportFiles(".", plan.Removals, nil); err != nil {
		return err
	}

	// Keep the workspace in step with the freshly-written JSONs
	RefreshWorkspaceAfterPull(".")

	// Update config
	config.Sync.LastSync = syncedAt
	if err := config.Save("."); err != nil {
		return wegerrors.Config("site.toml", "write", err)
	}

	// Check for changes and commit. Only the export is staged: in a
	// subdirectory (weg -C), the rest of the repository is not the site's.
	gitStatus := exec.Command("git", "status", "--porcelain", "--", ".")
	statusOutput, _ := gitStatus.Output()
	if len(statusOutput) == 0 {
		output.Print("Already up to date")
		return nil
	}

	gitAdd := exec.Command("git", "add", "-A", "--", ".")
	if err := gitAdd.Run(); err != nil {
		return fmt.Errorf("failed to stage changes: %w", err)
	}

	commitMsg := pullMessage
	if commitMsg == "" {
		commitMsg = fmt.Sprintf("Pull from %s at %s",
			config.Site.URL, time.Now().Format("2006-01-02 15:04"))
	}
	gitCommit := exec.Command("git", "commit", "-m", commitMsg, "--", ".")
	if out, err := gitCommit.CombinedOutput(); err != nil {
		return wegerrors.Operation("git commit", strings.TrimSpace(string(out)), err)
	}

	output.Print("Changes committed")
	return nil
}

// pullWithHistory replays Version records created since last_sync as individual
// authored commits, starting each document from its committed file, then
// reconciles the current state into a final snapshot commit. last_sync is
// written only right before that commit (and lands in it), so a failed pull
// re-fetches the same window on the next run.
func pullWithHistory(ctx context.Context, config *remote.SiteConfig, fetcher *history.Fetcher, result *remote.FetchResult, syncedAt time.Time) error {
	return reconstructHistory(ctx, historyRun{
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
				return nil, wegerrors.Config("site.toml", "write", err)
			}
			return func() {
				config.Sync.LastSync = prev
				if err := config.Save("."); err != nil {
					output.Warningf("Could not restore last_sync in site.toml: %v", err)
				}
			}, nil
		},
	})
}
