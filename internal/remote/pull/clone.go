/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package pull

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/history"
	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/workspace"
)

// CloneOptions holds the clone command's flags. SavePushBaseline records
// the clone's HEAD as the push baseline; the push command owns it. Events
// receives the clone's progress, and Prompt asks for the credentials the
// flags, environment and saved credentials do not give; without a Prompt
// the clone cannot ask, as with NonInteractive. Runner starts git.
type CloneOptions struct {
	APIKey, APISecret, Modules, Exclude string
	NonInteractive, NoHistory           bool
	SavePushBaseline                    func(dir string)
	Events                              Sink
	Prompt                              Prompter
	Runner                              run.Runner
}

// Clone clones a remote site's customizations into a new git-backed
// directory: args[0] is the site URL, args[1] the optional directory.
func Clone(ctx context.Context, args []string, opts CloneOptions) error {
	e := newEngine(opts.Events)
	e.git = gitx.New(opts.Runner)
	siteURL := args[0]

	// Parse URL to extract site name
	parsedURL, err := url.Parse(siteURL)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}

	// Ensure scheme is set; upgrade to https for non-localhost
	isLocalhost := strings.Contains(parsedURL.Hostname(), "localhost") ||
		parsedURL.Hostname() == "127.0.0.1" ||
		strings.HasSuffix(parsedURL.Hostname(), ".local")

	if parsedURL.Scheme == "" {
		if isLocalhost {
			parsedURL.Scheme = "http"
		} else {
			parsedURL.Scheme = "https"
		}
		siteURL = parsedURL.String()
	} else if parsedURL.Scheme == "http" && !isLocalhost {
		// Upgrade to https for remote sites
		parsedURL.Scheme = "https"
		siteURL = parsedURL.String()
	}

	// Determine directory name
	var dirName string
	if len(args) > 1 {
		dirName = args[1]
	} else {
		// Use hostname without domain
		host := parsedURL.Hostname()
		parts := strings.Split(host, ".")
		dirName = parts[0]
	}

	// Check if directory already exists. A dir holding a staged version cache is
	// a resumable partial clone: keep the expensive cache, wipe the rest, rebuild.
	if _, err := os.Stat(dirName); err == nil {
		if _, err := os.Stat(filepath.Join(dirName, ".weg", "tmp", "versions")); err == nil {
			e.step("Resuming previous clone (reusing cached version history)...")
			if err := resetForResume(dirName); err != nil {
				return fmt.Errorf("failed to prepare resume: %w", err)
			}
		} else {
			return errs.Usage(errs.CodeExportExists, fmt.Sprintf("invalid path: directory %s already exists", dirName))
		}
	}

	// Get credentials - resolution hierarchy:
	// 1. Command flags
	// 2. Environment variables
	// 3. Global credentials (~/.config/weg/credentials.toml)
	// 4. Interactive prompt

	apiKey := opts.APIKey
	apiSecret := opts.APISecret
	siteHost := parsedURL.Hostname()
	fromGlobal := false

	// Try environment variables
	if apiKey == "" {
		apiKey = os.Getenv("WEG_API_KEY")
	}
	if apiSecret == "" {
		apiSecret = os.Getenv("WEG_API_SECRET")
	}

	// Try global credentials
	if apiKey == "" || apiSecret == "" {
		if remote.HasGlobalCredentials(siteHost) {
			globalCreds, err := remote.LoadGlobalCredentials()
			if err == nil {
				if auth := globalCreds.Sites[siteHost]; auth != nil {
					apiKey = auth.APIKey
					apiSecret = auth.APISecret
					fromGlobal = true
					e.step("Using saved credentials for %s", siteHost)
				}
			}
		}
	}

	// Interactive prompt if needed
	if apiKey == "" || apiSecret == "" {
		if opts.NonInteractive || opts.Prompt == nil {
			return errs.Usage(errs.CodeNoCredentials, "invalid credentials: credentials required: set WEG_API_KEY and WEG_API_SECRET, use --api-key/--api-secret, or save globally with 'weg remote login'")
		}

		e.step("")
		e.step("SECURITY SETUP REQUIRED")
		e.step("")
		e.step("Remote sync requires API access to modify site customizations.")
		e.step("Before proceeding, ensure you have API credentials for the site.")
		e.step("")
		e.step("To create API credentials on your Frappe site:")
		e.step("  1. Go to User Settings > API Access")
		e.step("  2. Generate a new API Key + Secret")
		e.step("  3. Ensure the user has permissions for customizations")
		e.step("")

		if apiKey == "" {
			if apiKey, err = opts.Prompt.Line("API Key: "); err != nil {
				return fmt.Errorf("failed to read the API key: %w", err)
			}
		}

		if apiSecret == "" {
			if apiSecret, err = opts.Prompt.Line("API Secret: "); err != nil {
				return fmt.Errorf("failed to read the API secret: %w", err)
			}
		}
	}

	if apiKey == "" || apiSecret == "" {
		return errs.Usage(errs.CodeNoCredentials, "invalid credentials: API key and secret are required")
	}

	// Create client and test connection
	e.note("Connecting to %s...\n", siteURL)
	client := remote.NewClient(siteURL, apiKey, apiSecret)

	if err := client.Ping(ctx); err != nil {
		return fmt.Errorf("failed to connect to site: %w", err)
	}
	e.step("Connected")

	// Offer to save credentials globally if not already from global
	if !fromGlobal && !opts.NonInteractive && opts.Prompt != nil {
		answer, err := opts.Prompt.Line("Save credentials globally for future use? [Y/n]: ")
		if err != nil {
			return fmt.Errorf("failed to read the answer: %w", err)
		}
		answer = strings.TrimSpace(strings.ToLower(answer))
		if answer == "" || answer == "y" || answer == "yes" {
			if err := remote.SaveGlobalCredentials(siteHost, &remote.CredentialAuth{
				APIKey:    apiKey,
				APISecret: apiSecret,
			}); err != nil {
				e.warn("Failed to save global credentials: %v", err)
			} else {
				e.step("Credentials saved to ~/.config/weg/credentials.toml")
			}
		}
	}

	// Get Frappe version
	frappeVersion, err := client.GetFrappeVersion(ctx)
	if err != nil {
		frappeVersion = "unknown"
	}
	e.step("Frappe version: %s", frappeVersion)

	// Create site config
	config := remote.NewSiteConfig(siteURL, dirName)
	config.Site.Frappe.Version = frappeVersion

	// Parse module filter
	if opts.Modules != "" {
		modules := strings.Split(opts.Modules, ",")
		for _, m := range modules {
			m = strings.TrimSpace(m)
			if m != "" {
				config.Modules[m] = remote.ModuleInfo{App: "_site", Sync: true}
			}
		}
	}

	// Parse exclude filter
	if opts.Exclude != "" {
		excludes := strings.Split(opts.Exclude, ",")
		for _, kind := range excludes {
			switch strings.TrimSpace(kind) {
			case "doctype":
				config.Sync.Entities.DocType = false
			case "custom_field":
				config.Sync.Entities.CustomField = false
			case "property_setter":
				config.Sync.Entities.PropertySetter = false
			case "client_script":
				config.Sync.Entities.ClientScript = false
			case "server_script":
				config.Sync.Entities.ServerScript = false
			case "report":
				config.Sync.Entities.Report = false
			case "print_format":
				config.Sync.Entities.PrintFormat = false
			case "workflow":
				config.Sync.Entities.Workflow = false
			case "notification":
				config.Sync.Entities.Notification = false
			case "workspace":
				config.Sync.Entities.Workspace = false
			case "letter_head":
				config.Sync.Entities.LetterHead = false
			}
		}
	}

	// Create directory
	if err := os.MkdirAll(dirName, 0755); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}

	// Initialize git repo
	e.step("Initializing git repository...")
	if err := e.git.Run(ctx, dirName, "init"); err != nil {
		return fmt.Errorf("failed to initialize git: %w", err)
	}

	// Save config
	if err := config.Save(dirName); err != nil {
		return errs.Failure(errs.CodeConfig, "failed to write site.toml", err)
	}

	// Save credentials (gitignored)
	creds := &remote.Credentials{
		Auth: remote.CredentialAuth{
			APIKey:    apiKey,
			APISecret: apiSecret,
		},
	}
	if err := creds.Save(dirName); err != nil {
		return errs.Failure(errs.CodeConfig, "failed to write credentials", err)
	}

	// Ensure credentials are gitignored
	if err := export.WriteStateIgnore(dirName); err != nil {
		return fmt.Errorf("failed to create gitignore: %w", err)
	}

	// Create modules.txt
	modulesFile := filepath.Join(dirName, "modules.txt")
	if err := os.WriteFile(modulesFile, []byte(""), 0644); err != nil {
		return fmt.Errorf("failed to create modules.txt: %w", err)
	}

	// Fetch entities. The sync time is taken before the fetch: a site change
	// made while it runs is then picked up again by the next pull instead of
	// being missed.
	e.step("Fetching customizations...")
	syncedAt := time.Now()
	fetcher := history.NewFetcher(client, config)
	result, err := fetcher.FetchAll(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch customizations: %w", err)
	}

	// Update config with discovered modules and apps
	for name, info := range result.Modules {
		if _, exists := config.Modules[name]; !exists {
			config.Modules[name] = info
		}
	}
	for name, info := range result.Apps {
		config.Site.Apps[name] = info
	}

	// Write entities to disk (only if not doing history reconstruction)
	// When doing history reconstruction, entities are written incrementally per commit
	writeEntitiesUpfront := opts.NoHistory
	if writeEntitiesUpfront {
		if err := e.writeAllEntities(dirName, result.Entities, modulesFile); err != nil {
			return err
		}
	}

	// Update sync timestamp
	config.Sync.LastSync = syncedAt
	if err := config.Save(dirName); err != nil {
		return errs.Failure(errs.CodeConfig, "failed to write site.toml", err)
	}

	// Create git commits
	if opts.NoHistory {
		// Simple: single initial commit
		e.step("Creating initial commit...")
		if err := e.git.Run(ctx, dirName, "add", "-A"); err != nil {
			return fmt.Errorf("failed to stage files: %w", err)
		}

		commitMsg := fmt.Sprintf("Initial clone from %s\n\nFrappe version: %s\nEntities: %d",
			siteURL, frappeVersion, len(result.Entities))
		// An empty site leaves nothing to commit, which is fine.
		_ = e.git.Commit(ctx, dirName, commitMsg)
	} else {
		// Clone replays the entire history up to the sync time: zero
		// `since` = no lower bound. Later Versions belong to the next pull.
		if err := e.reconstructHistory(ctx, historyRun{
			dir:           dirName,
			siteURL:       siteURL,
			frappeVersion: frappeVersion,
			modulesFile:   modulesFile,
			fetcher:       fetcher,
			result:        result,
			until:         syncedAt,
		}); err != nil {
			return err
		}
	}

	// Initialize workspace
	e.step("Initializing workspace...")
	e.initWorkspace(dirName)

	// Everything in HEAD came from the site, so record it as the push baseline.
	// Without this, the first `weg remote push` diffs against the root commit
	// and replays the entire reconstructed history back at the site.
	opts.SavePushBaseline(dirName)

	// Summary
	e.step("")
	e.step("Cloned to %s/", dirName)
	e.step("")
	e.step("  Entities: %d", len(result.Entities))
	e.step("  Modules:  %d", len(modules(result.Entities)))
	e.step("")
	e.step("Next steps:")
	e.step("  cd %s", dirName)
	e.step("  weg remote status       # Check sync state")
	e.step("  weg remote push         # Push local changes")

	return nil
}

func modules(entities []remote.Entity) map[string]bool {
	m := make(map[string]bool)
	for _, e := range entities {
		m[e.Module] = true
	}
	return m
}

// historyRun configures one run of the version-history pipeline.
type historyRun struct {
	dir           string
	siteURL       string
	frappeVersion string
	modulesFile   string
	fetcher       *history.Fetcher
	result        *remote.FetchResult

	// since/until bound the replayed Version records: zero since replays the
	// whole history (clone), a non-zero since only what is newer (pull).
	since, until time.Time

	// fromCommitted starts each document's replay from its committed file
	// (pull); otherwise documents are replayed from nothing (clone).
	fromCommitted bool

	// recordSync runs right before the final commit is staged (pull: writes
	// the new last_sync so it lands in that commit). The returned restore
	// puts the previous value back if that commit fails. May be nil.
	recordSync func() (restore func(), err error)
}

// commitFinal writes the new sync state, stages everything under run.dir and
// commits it with the given author and message. Only run.dir is staged and
// committed: when the export is a subdirectory of a larger repository, the
// rest of that repository is left as it was. If staging or the commit fails,
// the sync state is restored, so the next run covers the same window again.
func commitFinal(ctx context.Context, git gitx.Git, run historyRun, author, msg string) error {
	restore := func() {}
	if run.recordSync != nil {
		r, err := run.recordSync()
		if err != nil {
			return err
		}
		restore = r
	}
	err := func() error {
		if err := git.Run(ctx, run.dir, "add", "-A", "--", "."); err != nil {
			return err
		}
		staged, err := git.HasStaged(ctx, run.dir, ".")
		if err != nil || !staged {
			return err
		}
		return git.CommitAuthored(ctx, run.dir, author, "", msg, ".")
	}()
	if err != nil {
		restore()
	}
	return err
}

// reconstructHistory runs the streaming version-history pipeline: a parallel,
// resumable fetch to an on-disk cache, forward reconstruction into per-version
// commits (bounded memory), then a reconcile to the current site state.
//
// The trailing reconcile commit captures any current-state changes not
// attributable to a Version record, so nothing is dropped.
//
// If the version history cannot be fetched, the current state is committed
// as a single snapshot (so the working tree is usable) and an error is still
// returned: the run exits non-zero so automation notices that no per-change
// history was recorded for the window. A git failure while replaying stops
// the run before the reconcile commit and, on a pull, rolls the replayed
// commits back, so a rerun neither builds on a truncated replay nor commits
// its changes twice.
func (e *engine) reconstructHistory(ctx context.Context, run historyRun) error {
	// Ctrl-C or SIGTERM stops the run at the next commit boundary, so the
	// rollback below runs instead of the process dying mid-replay.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Git runs to completion even after an interrupt: killing a commit
	// midway leaves .git/index.lock behind and breaks the rollback.
	gitCtx := context.WithoutCancel(ctx)

	startHead := ""
	if run.fromCommitted {
		startHead = e.git.Head(gitCtx, run.dir)
	}
	touched := make(map[string]bool)
	err := e.replayHistory(ctx, run, touched)
	var fallback *historyFallbackError
	if err == nil || startHead == "" || errors.As(err, &fallback) {
		return err
	}
	if len(touched) == 0 && e.git.Head(gitCtx, run.dir) == startHead {
		return err // stopped before writing anything
	}
	if rbErr := e.restoreExport(gitCtx, run.dir, startHead, touched); rbErr != nil {
		return fmt.Errorf("%w; restoring the export to %s also failed: %v", err, startHead, rbErr)
	}
	e.warn("Restored the export to %s (no commits kept, last_sync unchanged); rerun to replay the window", startHead)
	return err
}

// historyFallbackError reports that the version history was unavailable and
// the current state was committed as a snapshot instead. The snapshot is
// kept: only the history is missing.
type historyFallbackError struct{ err error }

func (e *historyFallbackError) Error() string {
	return "version history unavailable; committed a snapshot without per-change history: " + e.err.Error()
}
func (e *historyFallbackError) Unwrap() error { return e.err }

// replayHistory does the work of reconstructHistory, recording in touched
// every path (relative to run.dir) it writes or removes. Its git commands
// are not cancelled with ctx; see reconstructHistory.
func (e *engine) replayHistory(ctx context.Context, run historyRun, touched map[string]bool) error {
	gitCtx := context.WithoutCancel(ctx)
	dirName, fetcher, result := run.dir, run.fetcher, run.result
	tmpDir := filepath.Join(dirName, ".weg", "tmp", "versions")
	touchExport := func() {
		for _, ent := range result.Entities {
			// A refused path is never written, so there is nothing to restore.
			if export.CheckExportPath(ent.FilePath) == nil {
				touched[ent.FilePath] = true
			}
		}
		if rel, err := filepath.Rel(dirName, run.modulesFile); err == nil {
			touched[filepath.ToSlash(rel)] = true
		}
		touched[".weg/site.toml"] = true
	}

	// Version.creation is naive site-local time: resolve the site's zone so
	// the window filter and the commit dates use the true offset.
	// A clone replays everything, so a wrong zone only shifts commit dates.
	// A pull's window would start hours off, replaying Versions the last pull
	// covered (false reverts, duplicates) or skipping some: stop before
	// fetching anything, leaving the export and last_sync untouched.
	loc, tzErr := fetcher.SiteLocation(ctx)
	switch {
	case tzErr != nil && !run.since.IsZero():
		return errs.Failure(errs.CodeFailure, "pull failed: cannot place last_sync in site time, so the version window is unknown; nothing was replayed and last_sync is unchanged", tzErr)
	case tzErr != nil:
		e.warn("%v; treating site times as UTC, so commit dates may be off by the site's UTC offset", tzErr)
	default:
		e.step("Site time zone: %s", loc)
	}
	window := history.HistoryWindow{Since: run.since, Until: run.until, Location: loc}

	// What has local work not yet pushed is read before the replay commits
	// anything, so the pull's own commits never count as local work.
	// The committed export is read now too: what the pull removes is
	// planned against it before the replay changes anything.
	var local localState
	var committed map[string][]byte
	if run.fromCommitted {
		local = readLocalState(gitCtx, e.git, dirName)
		var err error
		if committed, err = readCommittedFiles(gitCtx, e.git, dirName); err != nil {
			return fmt.Errorf("failed to read the committed export: %w", err)
		}
	}

	// Phase 1: fetch versions to disk in parallel, resuming from any cursors.
	e.step("Fetching version history...")
	var mu sync.Mutex
	counts := map[string]int{}
	err := fetcher.FetchVersionsToDisk(ctx, tmpDir, window, func(dt string, n int) {
		mu.Lock()
		defer mu.Unlock()
		counts[dt] = n
		total := 0
		for _, c := range counts {
			total += c
		}
		e.count("fetched version records", total)
	})
	if ctx.Err() != nil {
		return fmt.Errorf("interrupted while fetching version history (rerun to resume): %w", ctx.Err())
	}
	if err != nil {
		touchExport()
		return e.snapshotAfterHistoryFailure(ctx, run, local, committed, err)
	}

	// Frappe writes no Version on delete; its Deleted Document rows say who
	// deleted what, and when. They only credit and date a removal the site
	// confirms: without them a confirmed deletion lands in the reconcile
	// commit.
	deletions, err := fetcher.FetchDeletions(ctx, window)
	if err != nil {
		e.warn("Could not read the site's Deleted Document rows (%v); deletions land in the reconcile commit instead of in commits by who deleted them", err)
		deletions = nil
	} else if len(deletions) > 0 {
		e.step("  fetched %d deleted documents", len(deletions))
	}

	// A pull asks the site about every committed record the fetch does not
	// reproduce before anything is replayed: a deletion is replayed only
	// for a record the site confirms is gone (or exports again).
	var plan *history.StalePlan
	if run.fromCommitted {
		plan = e.planStaleExport(ctx, committed, result, fetcher, local, deletions)
		deletions = plan.Deletions
	}

	// Phase 2: determine which DocType histories are in scope.
	customDoctypes, err := fetcher.ResolveCustomDoctypes(ctx, tmpDir, customDoctypeSet(result.Entities))
	if err != nil {
		return fmt.Errorf("failed to resolve custom doctypes: %w", err)
	}

	opts := history.HistoryOptions{Window: window, Deletions: deletions, Baseline: committed}

	// Resolve author names so git blame shows who changed what.
	users := func(emails []string) map[string]remote.UserInfo {
		e.step("Fetching user information...")
		u, err := fetcher.Client.GetUsers(context.WithoutCancel(ctx), emails)
		if err != nil {
			e.warn("Could not resolve author names (using emails): %v", err)
			return nil
		}
		return u
	}

	// Phase 3: replay history forward into per-version commits.
	e.step("Reconstructing history...")
	commitCount := 0
	hist, err := fetcher.StreamHistory(tmpDir, customDoctypes, result.Entities, users, opts, func(c history.ReconstructedCommit) error {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("interrupted: %w", err)
		}
		for _, p := range c.Removed {
			if local.changed[p] {
				e.warn("%s was deleted on the site (%s), so the pull removes it, but it had local changes not yet pushed: uncommitted edits are gone from the working tree, committed ones stay in git history", p, c.Author)
			}
		}
		committed, err := applyReplayedCommit(gitCtx, e.git, dirName, c, touched)
		if committed {
			commitCount++
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("history replay stopped after %d commits, before the reconcile commit: %w", commitCount, err)
	}
	if hist.OutsideWindow > 0 {
		e.step("Skipped %d version records outside the window (already replayed)", hist.OutsideWindow)
	}
	if hist.Unexported > 0 {
		e.step("Skipped %d version records of documents outside the export", hist.Unexported)
	}
	if hist.Deletions > 0 {
		e.step("Replayed %d deletions", hist.Deletions)
	}
	if hist.DeletionsUnexported > 0 {
		e.step("Skipped %d deletions of documents outside the export", hist.DeletionsUnexported)
	}
	if n := len(hist.Dropped); n > 0 {
		e.warn("Dropped %d version records that cannot be replayed:", n)
		for i, d := range hist.Dropped {
			if i == 10 {
				e.warn("  ... and %d more", n-i)
				break
			}
			e.warn("  %s", d)
		}
	}

	// Phase 4: reconcile to the authoritative current state. A pull also
	// removes the planned files the replay has not removed already: a
	// confirmed deletion with no Deleted Document row in the window, a
	// module move's old path, a DocType that is no longer custom.
	touchExport()
	if err := e.writeAllEntities(dirName, result.Entities, run.modulesFile); err != nil {
		return err
	}
	if run.fromCommitted {
		if err := e.removeExportFiles(gitCtx, dirName, plan.Removals, touched); err != nil {
			return err
		}
	} else if len(result.ModuleLookupFailed) == 0 {
		// A clone holds only what its replay wrote: a document with history
		// that the fetch no longer has was deleted or renamed away. Keep its
		// history, drop it from HEAD, unless its type's fetch was incomplete.
		currentPaths := entityPathSet(result.Entities)
		for p := range hist.SeenPaths {
			if currentPaths[p] {
				continue
			}
			if et, ok := history.EntityTypeOfPath(p); ok && len(result.Incomplete[et]) > 0 {
				continue
			}
			if err := export.CheckExportPath(p); err != nil {
				return err
			}
			touched[p] = true
			if err := e.git.Run(gitCtx, dirName, "rm", "-q", "-f", "--ignore-unmatch", "--", p); err != nil {
				return err
			}
		}
	}
	// Keep the workspace in step with the reconciled JSONs so the refreshed
	// files land in the same reconcile commit.
	e.refreshWorkspace(dirName)
	if err := commitFinal(gitCtx, e.git, run, "Weg <noreply@weg.io>",
		fmt.Sprintf("chore(sync): reconcile to current site state\n\nSource: %s", run.siteURL)); err != nil {
		return fmt.Errorf("reconcile commit: %w", err)
	}

	e.step("Reconstructed %d commits from version history", commitCount)

	// Success: drop the staging cache.
	os.RemoveAll(filepath.Join(dirName, ".weg", "tmp"))
	return nil
}

// applyReplayedCommit writes or removes a replayed commit's files and
// commits only those, with the commit's author and date: anything else
// already staged must not be credited to the site user. Every path is
// checked to stay inside the export before it is touched. It reports
// whether a commit was made (none when the files were already as replayed).
func applyReplayedCommit(ctx context.Context, git gitx.Git, dir string, c history.ReconstructedCommit, touched map[string]bool) (bool, error) {
	paths := append([]string(nil), c.Removed...)
	if c.FilePath != "" {
		paths = append(paths, c.FilePath)
	}
	if len(paths) == 0 {
		return false, nil
	}
	for _, p := range paths {
		if err := export.CheckExportPath(p); err != nil {
			return false, err
		}
	}
	if len(c.Removed) > 0 {
		for _, p := range c.Removed {
			touched[p] = true
		}
		if err := git.Run(ctx, dir, append([]string{"rm", "-q", "-f", "--ignore-unmatch", "--"}, c.Removed...)...); err != nil {
			return false, err
		}
	}
	if c.FilePath != "" {
		touched[c.FilePath] = true
		if err := writeFileContent(dir, c.FilePath, c.Content); err != nil {
			return false, err
		}
		if err := git.Run(ctx, dir, "add", "--", c.FilePath); err != nil {
			return false, err
		}
	}
	staged, err := git.HasStaged(ctx, dir, paths...)
	if err != nil || !staged {
		return false, err
	}
	if err := git.CommitAuthored(ctx, dir, c.Author, formatGitDate(c.When), c.Message, paths...); err != nil {
		return false, fmt.Errorf("commit %s (%s): %w", strings.Join(paths, ", "), c.VersionName, err)
	}
	return true, nil
}

// removeExportFiles removes the given files from the index and the working
// tree, recording them in touched (when given), and prints them. A file
// already gone (a replayed deletion removed it) is skipped.
func (e *engine) removeExportFiles(ctx context.Context, dir string, planned []history.Removal, touched map[string]bool) error {
	var removals []history.Removal
	for _, r := range planned {
		if err := export.CheckExportPath(r.Path); err != nil {
			return err
		}
		if _, err := os.Lstat(filepath.Join(dir, r.Path)); err == nil {
			removals = append(removals, r)
		}
	}
	if len(removals) == 0 {
		return nil
	}
	paths := make([]string, 0, len(removals))
	for _, r := range removals {
		paths = append(paths, r.Path)
	}
	for _, p := range paths {
		if touched != nil {
			touched[p] = true
		}
	}
	if err := e.git.RunPaths(ctx, dir, paths, "rm", "-q", "-f", "--ignore-unmatch"); err != nil {
		return err
	}
	e.step("Removed %d files the site no longer has:", len(removals))
	for _, r := range removals {
		e.step("  - %s (%s)", r.Path, r.Reason)
	}
	return nil
}

// planStaleExport plans, with history.Fetcher.PlanStale, what a pull removes
// from the committed export (path -> content) and which of the window's
// deletions it replays, and warns about what it keeps and why. Rows the
// site still has are merged back into result.
func (e *engine) planStaleExport(ctx context.Context, committed map[string][]byte, result *remote.FetchResult, fetcher *history.Fetcher, local localState, deletions []remote.VersionRecord) *history.StalePlan {
	for et, docs := range result.Incomplete {
		e.warn("Could not read %d %s documents, so no %s file is removed: %s",
			len(docs), et, et, strings.Join(docs, "; "))
	}
	if n := len(result.ModuleLookupFailed); n > 0 {
		e.warn("Could not read the module of %d DocTypes, so no file is removed: %s",
			n, strings.Join(result.ModuleLookupFailed, "; "))
	}
	ev := history.StaleEvidence{Committed: committed, Local: local.changed, HasBaseline: local.hasBaseline, Deletions: deletions}
	if local.err != nil {
		ev.Hold = local.err.Error() + ", so local work cannot be told apart"
	}
	plan := fetcher.PlanStale(ctx, result, ev)
	if n := len(plan.Skipped); n > 0 {
		e.warn("Not replaying %d deletions of records the site did not confirm are gone:", n)
		for _, s := range plan.Skipped {
			e.warn("  %s", s)
		}
	}
	if n := len(plan.Kept); n > 0 {
		e.warn("Kept %d files or rows the fetch did not produce:", n)
		for _, k := range plan.Kept {
			e.warn("  %s", k)
		}
	}
	return plan
}

// localState is the export's local work a push has yet to send.
type localState struct {
	changed     map[string]bool // paths under the export dir, relative to it
	hasBaseline bool            // .weg/last_push_commit names a commit here
	err         error           // the local work cannot be told
}

// readLocalState returns the paths under dir (relative to it) with local
// work a push has yet to send: changes not committed, and changes committed
// since the push baseline (.weg/last_push_commit), when there is one. It
// fails when the baseline is not a commit of this repository, since the
// local work then cannot be told apart. The baseline is read from a file,
// so one git would read as an option is not a commit here either.
func readLocalState(ctx context.Context, git gitx.Git, dir string) localState {
	st := localState{changed: make(map[string]bool)}
	if git.Head(ctx, dir) == "" {
		return st
	}
	revs := [][]string{{"HEAD"}}
	if data, err := os.ReadFile(filepath.Join(dir, ".weg", "last_push_commit")); err == nil {
		if base := strings.TrimSpace(string(data)); base != "" {
			if !git.IsCommit(ctx, dir, base) {
				st.err = fmt.Errorf("the push baseline %s in .weg/last_push_commit is not a commit here", base)
				return st
			}
			st.hasBaseline = true
			revs = append(revs, []string{base, "HEAD"})
		}
	}
	for _, r := range revs {
		out, err := git.DiffNameOnly(ctx, dir, "", r...)
		if err != nil {
			st.err = errs.Failure(errs.CodeGit, "git diff failed: could not list local changes", err)
			return st
		}
		for _, p := range strings.Split(string(out), "\x00") {
			if p != "" {
				st.changed[p] = true
			}
		}
	}
	return st
}

// outsideExport reports whether a path under the export directory is weg's
// own state or the workspace rather than exported site content.
func outsideExport(p string) bool {
	return strings.HasPrefix(p, ".weg/") || strings.HasPrefix(p, workspace.WorkspaceDir+"/")
}

// snapshotAfterHistoryFailure commits the current state as one snapshot when
// the version history could not be fetched, then returns an error so the run
// still exits non-zero. The staged cache is kept for a resume.
func (e *engine) snapshotAfterHistoryFailure(ctx context.Context, run historyRun, local localState, committed map[string][]byte, fetchErr error) error {
	dirName := run.dir
	e.warn("history-fallback: version history could not be fetched: %v", fetchErr)
	var plan *history.StalePlan
	if run.fromCommitted {
		plan = e.planStaleExport(ctx, committed, run.result, run.fetcher, local, nil)
	}
	if err := e.writeAllEntities(dirName, run.result.Entities, run.modulesFile); err != nil {
		return err
	}
	// Git is not cancelled with ctx; see reconstructHistory.
	gitCtx := context.WithoutCancel(ctx)
	if plan != nil {
		if err := e.removeExportFiles(gitCtx, dirName, plan.Removals, nil); err != nil {
			return err
		}
	}
	e.refreshWorkspace(dirName)

	var msg, retry string
	if !run.fromCommitted {
		msg = fmt.Sprintf("Initial clone from %s\n\nFrappe version: %s\nEntities: %d (history pending)",
			run.siteURL, run.frappeVersion, len(run.result.Entities))
		retry = "rerun clone to resume the history"
	} else {
		msg = fmt.Sprintf("chore(sync): snapshot pull from %s\n\nEntities: %d (history pending)",
			run.siteURL, len(run.result.Entities))
		retry = "the site changes in this window are committed without per-change history"
	}
	if err := commitFinal(gitCtx, e.git, run, "", msg); err != nil {
		return fmt.Errorf("snapshot commit after history failure: %w", err)
	}
	e.warn("history-fallback: committed the current state as a single snapshot; %s", retry)
	return &historyFallbackError{err: fetchErr}
}

// restoreExport undoes a failed pull: HEAD goes back to startHead and every
// path the pull wrote or removed gets its startHead content back (or is
// removed, if startHead did not have it). Staged changes to other paths are
// kept. Those paths were already overwritten with site content by the pull,
// so restoring them loses nothing that was not lost already.
func (e *engine) restoreExport(ctx context.Context, dir, startHead string, touched map[string]bool) error {
	if e.git.Head(ctx, dir) != startHead {
		if err := e.git.ResetSoft(ctx, dir, startHead); err != nil {
			return err
		}
	}
	out, err := e.git.ListTree(ctx, dir, startHead, true)
	if err != nil {
		return errs.Failure(errs.CodeGit, "git ls-tree failed: could not list "+startHead, err)
	}
	inHead := make(map[string]bool)
	for _, p := range strings.Split(string(out), "\x00") {
		inHead[p] = true
	}
	var restore, remove []string
	for p := range touched {
		if !filepath.IsLocal(p) {
			continue // never written: paths are checked before they are touched
		}
		if inHead[p] {
			restore = append(restore, p)
		} else {
			remove = append(remove, p)
		}
	}
	sort.Strings(restore)
	sort.Strings(remove)
	if len(restore) > 0 {
		if err := e.git.CheckoutPaths(ctx, dir, startHead, restore); err != nil {
			return err
		}
	}
	if len(remove) > 0 {
		if err := e.git.RunPaths(ctx, dir, remove, "rm", "-q", "--cached", "--ignore-unmatch"); err != nil {
			return err
		}
		for _, p := range remove {
			if err := os.Remove(filepath.Join(dir, p)); err != nil && !os.IsNotExist(err) {
				e.warn("Could not remove %s left by the failed pull: %v", p, err)
			}
		}
	}
	return nil
}

// customDoctypeSet is the set of currently-custom DocType names (custom=1).
func customDoctypeSet(entities []remote.Entity) map[string]bool {
	set := make(map[string]bool)
	for _, e := range entities {
		if e.Type == remote.EntityDocType {
			set[e.Name] = true
		}
	}
	return set
}

// entityPathSet is the set of file paths for the current entities.
func entityPathSet(entities []remote.Entity) map[string]bool {
	set := make(map[string]bool)
	for _, e := range entities {
		set[e.FilePath] = true
	}
	return set
}

// resetForResume preserves the .weg version cache and credentials, wiping the
// rest so a resumed clone rebuilds cleanly from the cached (expensive) JSONL.
func resetForResume(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == ".weg" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	wegEntries, err := os.ReadDir(filepath.Join(dir, ".weg"))
	if err != nil {
		return err
	}
	for _, e := range wegEntries {
		if e.Name() == "tmp" || e.Name() == "credentials.toml" {
			continue
		}
		os.RemoveAll(filepath.Join(dir, ".weg", e.Name()))
	}
	return nil
}

// ReadCommittedFiles is readCommittedFiles for the push command, which stays
// in cmd/remote until phase 8 and has no context to pass.
func ReadCommittedFiles(dir string) (map[string][]byte, error) {
	return readCommittedFiles(context.Background(), gitx.New(run.Exec{}), dir)
}

// readCommittedFiles returns the JSON files committed at HEAD under dir (path
// relative to dir -> content), outside .weg/ and the workspace. An unborn HEAD
// yields an empty map. Reading HEAD rather than the working tree keeps
// uncommitted local edits out of the replayed site history.
//
// The export may be a subdirectory of the repository (weg -C catalog), so
// paths are listed relative to dir, the way every other git call here and
// the entity file paths see them.
func readCommittedFiles(ctx context.Context, git gitx.Git, dir string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	if git.Head(ctx, dir) == "" {
		return files, nil
	}
	out, err := git.ListTree(ctx, dir, "HEAD", false)
	if err != nil {
		return nil, errs.Failure(errs.CodeGit, "git ls-tree failed: could not list HEAD", err)
	}

	var paths []string
	var batch bytes.Buffer
	for _, entry := range bytes.Split(out, []byte{0}) {
		// "<mode> <type> <sha>\t<path>"
		meta, path, ok := strings.Cut(string(entry), "\t")
		if !ok || !strings.HasSuffix(path, ".json") || !strings.Contains(meta, " blob ") || outsideExport(path) {
			continue
		}
		fields := strings.Fields(meta)
		paths = append(paths, path)
		batch.WriteString(fields[2] + "\n")
	}
	if len(paths) == 0 {
		return files, nil
	}

	blobs, err := git.Input(ctx, dir, &batch, "cat-file", "--batch")
	if err != nil {
		return nil, errs.Failure(errs.CodeGit, "git cat-file failed: could not read HEAD blobs", err)
	}
	r := bufio.NewReader(bytes.NewReader(blobs))
	for _, path := range paths {
		header, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("git cat-file: truncated output at %s", path)
		}
		var sha, kind string
		var size int
		if _, err := fmt.Sscanf(header, "%s %s %d", &sha, &kind, &size); err != nil {
			return nil, fmt.Errorf("git cat-file: unexpected header %q", strings.TrimSpace(header))
		}
		content := make([]byte, size)
		if _, err := io.ReadFull(r, content); err != nil {
			return nil, fmt.Errorf("git cat-file: short read for %s: %w", path, err)
		}
		if _, err := r.ReadByte(); err != nil { // trailing newline
			return nil, fmt.Errorf("git cat-file: truncated output at %s", path)
		}
		files[path] = content
	}
	return files, nil
}

// initWorkspace sets up the workspace directory with gitignore and pre-commit hooks
func (e *engine) initWorkspace(baseDir string) {
	// Create workspace directory
	workspaceDir := filepath.Join(baseDir, workspace.WorkspaceDir)
	os.MkdirAll(workspaceDir, 0755)

	// Add to gitignore
	gitignorePath := filepath.Join(baseDir, ".gitignore")
	content := ""
	if data, err := os.ReadFile(gitignorePath); err == nil {
		content = string(data)
	}

	// Add workspace to gitignore if not present
	if !strings.Contains(content, workspace.WorkspaceDir) {
		f, err := os.OpenFile(gitignorePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err == nil {
			defer f.Close()
			if content != "" && content[len(content)-1] != '\n' {
				f.WriteString("\n")
			}
			f.WriteString("\n# Expanded workspace for code editing\n")
			f.WriteString(workspace.WorkspaceDir + "/\n")
		}
	}

	// Create pre-commit config if it doesn't exist
	precommitPath := filepath.Join(baseDir, ".pre-commit-config.yaml")
	if _, err := os.Stat(precommitPath); os.IsNotExist(err) {
		precommitConfig := `# Pre-commit hooks for weg workspace
# Install with: pre-commit install

repos:
  # Collapse workspace before commit
  - repo: local
    hooks:
      - id: weg-workspace-collapse
        name: Collapse weg workspace
        entry: weg workspace collapse
        language: system
        pass_filenames: false
        files: ^weg_workspace/

  # Python linting with ruff
  - repo: https://github.com/astral-sh/ruff-pre-commit
    rev: v0.4.4
    hooks:
      - id: ruff
        files: ^weg_workspace/.*\.py$
        args: [--fix]
      - id: ruff-format
        files: ^weg_workspace/.*\.py$
`
		os.WriteFile(precommitPath, []byte(precommitConfig), 0644)
	}

	e.step("Workspace initialized")
}

// writeAllEntities writes the current state of every entity to disk and updates
// modules.txt. Used for --no-history clones and as a fallback whenever version
// history is unavailable, so the working tree is never left empty.
func (e *engine) writeAllEntities(dirName string, entities []remote.Entity, modulesFile string) error {
	if len(entities) == 0 {
		return nil
	}

	var failed []string
	mods := make(map[string]bool)
	for _, entity := range entities {
		if err := export.WriteEntity(dirName, entity); err != nil {
			e.fail("Failed to write %s: %v", entity.Name, err)
			failed = append(failed, entity.Name)
			continue
		}
		mods[entity.Module] = true
	}

	// Sorted, so the same module set always writes the same file.
	moduleList := make([]string, 0, len(mods))
	for m := range mods {
		moduleList = append(moduleList, m)
	}
	sort.Strings(moduleList)
	modulesContent := strings.Join(moduleList, "\n") + "\n"
	if err := os.WriteFile(modulesFile, []byte(modulesContent), 0644); err != nil {
		return fmt.Errorf("failed to write %s: %w", modulesFile, err)
	}
	if len(failed) > 0 {
		return fmt.Errorf("failed to write %d entities: %s", len(failed), strings.Join(failed, ", "))
	}
	return nil
}

// writeFileContent writes JSON content to a file path through
// export.WriteEntity, so a replayed file matches the exported one byte for
// byte and passes the same path check.
func writeFileContent(baseDir, filePath string, content map[string]any) error {
	return export.WriteEntity(baseDir, remote.Entity{FilePath: filePath, Data: content})
}

// formatGitDate formats a replayed commit's time for git --date, keeping
// the site's UTC offset. A zero time (unparseable creation) yields "" so git
// uses the current time.
func formatGitDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}
