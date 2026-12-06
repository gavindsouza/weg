/*
Copyright © 2025 Gavin <me@gavv.in>
*/

// Package pull clones a remote Frappe site's customizations into a
// git-backed export and pulls the site's later changes into it, replaying
// the site's version history as authored commits.
package pull

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/gavindsouza/weg/internal/remote/workspace"
	"github.com/gavindsouza/weg/internal/run"
)

// CloneOptions holds the clone command's flags. Events receives the clone's
// progress, and Prompt asks for the credentials the flags, environment and
// saved credentials do not give; without a Prompt the clone cannot ask, as
// with NonInteractive. Runner starts git.
type CloneOptions struct {
	APIKey, APISecret, Modules, Exclude string
	NonInteractive, NoHistory           bool
	Events                              Sink
	Prompt                              Prompter
	Runner                              run.Runner

	writer writerKind // how the history replay records its commits
}

// cloneJob is one clone in progress: what each step of Clone works out
// for the steps after it.
type cloneJob struct {
	opts CloneOptions

	siteURL  string // with its scheme settled
	siteHost string
	dir      string

	apiKey, apiSecret string
	fromGlobal        bool // the credentials are the saved global ones

	client        *remote.Client
	frappeVersion string
	config        *remote.SiteConfig
	modulesFile   string

	fetcher  *history.Fetcher
	result   *remote.FetchResult
	syncedAt time.Time
}

// Clone clones a remote site's customizations into a new git-backed
// directory: args[0] is the site URL, args[1] the optional directory.
func Clone(ctx context.Context, args []string, opts CloneOptions) error {
	e := newEngine(opts.Events)
	e.git = gitx.New(opts.Runner)
	e.writer = opts.writer
	c, err := resolveSite(args)
	if err != nil {
		return err
	}
	c.opts = opts
	if err := e.prepareTarget(c.dir); err != nil {
		return err
	}
	if err := e.resolveCredentials(c); err != nil {
		return err
	}
	if err := e.connect(ctx, c); err != nil {
		return err
	}
	e.buildConfig(ctx, c)
	if err := e.initExport(ctx, c); err != nil {
		return err
	}
	if err := e.fetch(ctx, c); err != nil {
		return err
	}
	if err := e.record(ctx, c); err != nil {
		return err
	}
	e.finish(ctx, c)
	return nil
}

// resolveSite settles the site URL's scheme and the clone's directory. A URL
// without a scheme gets http for a local host and https otherwise, and http
// to any other host is upgraded to https. The directory is args[1], or the
// first label of the host name.
func resolveSite(args []string) (*cloneJob, error) {
	parsedURL, err := url.Parse(args[0])
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	host := parsedURL.Hostname()
	isLocalhost := strings.Contains(host, "localhost") || host == "127.0.0.1" || strings.HasSuffix(host, ".local")
	c := &cloneJob{siteURL: args[0], siteHost: host}
	switch {
	case parsedURL.Scheme == "" && isLocalhost:
		parsedURL.Scheme = "http"
		c.siteURL = parsedURL.String()
	case parsedURL.Scheme == "", parsedURL.Scheme == "http" && !isLocalhost:
		parsedURL.Scheme = "https"
		c.siteURL = parsedURL.String()
	}
	if len(args) > 1 {
		c.dir = args[1]
	} else {
		c.dir = strings.Split(host, ".")[0]
	}
	return c, nil
}

// prepareTarget refuses a directory that already exists, unless it holds a
// staged version cache: that is a resumable partial clone, so the expensive
// cache is kept and the rest wiped for the rebuild.
func (e *engine) prepareTarget(dir string) error {
	if !exists(dir) {
		return nil
	}
	if !exists(filepath.Join(dir, export.VersionCacheDir)) {
		return errs.Usage(errs.CodeExportExists, fmt.Sprintf("invalid path: directory %s already exists", dir))
	}
	e.step("Resuming previous clone (reusing cached version history)...")
	if err := export.ResetForResume(dir); err != nil {
		return fmt.Errorf("failed to prepare resume: %w", err)
	}
	return nil
}

// exists reports whether path can be stat'ed.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// resolveCredentials takes the API key and secret from, in order: the
// flags, WEG_API_KEY and WEG_API_SECRET, the saved global credentials for
// the site (~/.config/weg/credentials.toml), and a prompt.
func (e *engine) resolveCredentials(c *cloneJob) error {
	c.apiKey, c.apiSecret = c.opts.APIKey, c.opts.APISecret
	if c.apiKey == "" {
		c.apiKey = os.Getenv("WEG_API_KEY")
	}
	if c.apiSecret == "" {
		c.apiSecret = os.Getenv("WEG_API_SECRET")
	}
	if c.apiKey == "" || c.apiSecret == "" {
		e.useSavedCredentials(c)
	}
	if c.apiKey == "" || c.apiSecret == "" {
		if err := e.promptCredentials(c); err != nil {
			return err
		}
	}
	if c.apiKey == "" || c.apiSecret == "" {
		return errs.Usage(errs.CodeNoCredentials, "invalid credentials: API key and secret are required")
	}
	return nil
}

// useSavedCredentials takes the site's saved global credentials, when
// there are any and they can be read.
func (e *engine) useSavedCredentials(c *cloneJob) {
	if !remote.HasGlobalCredentials(c.siteHost) {
		return
	}
	globalCreds, err := remote.LoadGlobalCredentials()
	if err != nil {
		return
	}
	auth := globalCreds.Sites[c.siteHost]
	if auth == nil {
		return
	}
	c.apiKey, c.apiSecret, c.fromGlobal = auth.APIKey, auth.APISecret, true
	e.step("Using saved credentials for %s", c.siteHost)
}

// securitySetup is what a clone says before it asks for credentials.
var securitySetup = []string{
	"",
	"SECURITY SETUP REQUIRED",
	"",
	"Remote sync requires API access to modify site customizations.",
	"Before proceeding, ensure you have API credentials for the site.",
	"",
	"To create API credentials on your Frappe site:",
	"  1. Go to User Settings > API Access",
	"  2. Generate a new API Key + Secret",
	"  3. Ensure the user has permissions for customizations",
	"",
}

// promptCredentials asks for the API key and secret not found elsewhere,
// or fails when the clone cannot ask.
func (e *engine) promptCredentials(c *cloneJob) error {
	if c.opts.NonInteractive || c.opts.Prompt == nil {
		return errs.Usage(errs.CodeNoCredentials, "invalid credentials: credentials required: "+
			"set WEG_API_KEY and WEG_API_SECRET, use --api-key/--api-secret, "+
			"or save globally with 'weg remote login'")
	}
	for _, line := range securitySetup {
		e.step("%s", line)
	}
	var err error
	if c.apiKey == "" {
		if c.apiKey, err = c.opts.Prompt.Line("API Key: "); err != nil {
			return fmt.Errorf("failed to read the API key: %w", err)
		}
	}
	if c.apiSecret == "" {
		if c.apiSecret, err = c.opts.Prompt.Line("API Secret: "); err != nil {
			return fmt.Errorf("failed to read the API secret: %w", err)
		}
	}
	return nil
}

// connect checks that the site answers with these credentials, then offers
// to save them globally.
func (e *engine) connect(ctx context.Context, c *cloneJob) error {
	e.note("Connecting to %s...\n", c.siteURL)
	c.client = remote.NewClient(c.siteURL, c.apiKey, c.apiSecret)
	if err := c.client.Ping(ctx); err != nil {
		return fmt.Errorf("failed to connect to site: %w", err)
	}
	e.step("Connected")
	return e.offerToSave(c)
}

// offerToSave asks whether to save credentials that did not come from the
// global file there, when the clone can ask. A failed save is reported and
// the clone goes on.
func (e *engine) offerToSave(c *cloneJob) error {
	if c.fromGlobal || c.opts.NonInteractive || c.opts.Prompt == nil {
		return nil
	}
	answer, err := c.opts.Prompt.Line("Save credentials globally for future use? [Y/n]: ")
	if err != nil {
		return fmt.Errorf("failed to read the answer: %w", err)
	}
	switch strings.TrimSpace(strings.ToLower(answer)) {
	case "", "y", "yes":
	default:
		return nil
	}
	auth := &remote.CredentialAuth{APIKey: c.apiKey, APISecret: c.apiSecret}
	if err := remote.SaveGlobalCredentials(c.siteHost, auth); err != nil {
		e.warn("Failed to save global credentials: %v", err)
		return nil
	}
	e.step("Credentials saved to ~/.config/weg/credentials.toml")
	return nil
}

// buildConfig builds the export's site.toml: the Frappe version ("unknown"
// when the site does not say), and the --modules and --exclude filters.
func (e *engine) buildConfig(ctx context.Context, c *cloneJob) {
	frappeVersion, err := c.client.GetFrappeVersion(ctx)
	if err != nil {
		frappeVersion = "unknown"
	}
	c.frappeVersion = frappeVersion
	e.step("Frappe version: %s", frappeVersion)

	c.config = remote.NewSiteConfig(c.siteURL, c.dir)
	c.config.Site.Frappe.Version = frappeVersion
	for _, m := range strings.Split(c.opts.Modules, ",") {
		if m = strings.TrimSpace(m); m != "" {
			c.config.Modules[m] = remote.ModuleInfo{App: "_site", Sync: true}
		}
	}
	excludeEntities(&c.config.Sync.Entities, c.opts.Exclude)
}

// excludable maps each entity kind --exclude accepts to its sync setting.
var excludable = map[string]func(*remote.EntitySyncSettings) *bool{
	"doctype":         func(s *remote.EntitySyncSettings) *bool { return &s.DocType },
	"custom_field":    func(s *remote.EntitySyncSettings) *bool { return &s.CustomField },
	"property_setter": func(s *remote.EntitySyncSettings) *bool { return &s.PropertySetter },
	"client_script":   func(s *remote.EntitySyncSettings) *bool { return &s.ClientScript },
	"server_script":   func(s *remote.EntitySyncSettings) *bool { return &s.ServerScript },
	"report":          func(s *remote.EntitySyncSettings) *bool { return &s.Report },
	"print_format":    func(s *remote.EntitySyncSettings) *bool { return &s.PrintFormat },
	"workflow":        func(s *remote.EntitySyncSettings) *bool { return &s.Workflow },
	"notification":    func(s *remote.EntitySyncSettings) *bool { return &s.Notification },
	"workspace":       func(s *remote.EntitySyncSettings) *bool { return &s.Workspace },
	"letter_head":     func(s *remote.EntitySyncSettings) *bool { return &s.LetterHead },
}

// excludeEntities turns off the sync of each kind in the comma-separated
// list. Kinds --exclude does not accept are ignored.
func excludeEntities(settings *remote.EntitySyncSettings, list string) {
	for _, kind := range strings.Split(list, ",") {
		if field, ok := excludable[strings.TrimSpace(kind)]; ok {
			*field(settings) = false
		}
	}
}

// initExport creates the export directory and its git repository, and
// writes site.toml, the (gitignored) credentials and an empty modules.txt.
func (e *engine) initExport(ctx context.Context, c *cloneJob) error {
	if err := export.Create(c.dir); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}
	e.step("Initializing git repository...")
	if err := e.git.Run(ctx, c.dir, "init"); err != nil {
		return fmt.Errorf("failed to initialize git: %w", err)
	}
	if err := c.config.Save(c.dir); err != nil {
		return errs.Failure(errs.CodeConfig, "failed to write site.toml", err)
	}
	creds := &remote.Credentials{Auth: remote.CredentialAuth{APIKey: c.apiKey, APISecret: c.apiSecret}}
	if err := creds.Save(c.dir); err != nil {
		return errs.Failure(errs.CodeConfig, "failed to write credentials", err)
	}
	if err := export.WriteStateIgnore(c.dir); err != nil {
		return fmt.Errorf("failed to create gitignore: %w", err)
	}
	c.modulesFile = filepath.Join(c.dir, export.ModulesFile)
	if err := export.CreateModules(c.modulesFile); err != nil {
		return fmt.Errorf("failed to create modules.txt: %w", err)
	}
	return nil
}

// fetch fetches the site's current entities and adds the modules and apps
// it found to the config. The sync time is taken before the fetch: a site
// change made while it runs is then picked up again by the next pull instead
// of being missed.
func (e *engine) fetch(ctx context.Context, c *cloneJob) error {
	e.step("Fetching customizations...")
	c.syncedAt = time.Now()
	c.fetcher = history.NewFetcher(c.client, c.config)
	result, err := c.fetcher.FetchAll(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch customizations: %w", err)
	}
	c.result = result
	for name, info := range result.Modules {
		if _, ok := c.config.Modules[name]; !ok {
			c.config.Modules[name] = info
		}
	}
	for name, info := range result.Apps {
		c.config.Site.Apps[name] = info
	}
	return nil
}

// record records the fetch in git. Without history the entities are written
// and committed at once; with it they are written commit by commit as the
// version history is replayed. Either way the sync time is saved first.
func (e *engine) record(ctx context.Context, c *cloneJob) error {
	if c.opts.NoHistory {
		if err := e.writeAllEntities(c.dir, c.result.Entities, c.modulesFile); err != nil {
			return err
		}
	}
	c.config.Sync.LastSync = c.syncedAt
	if err := c.config.Save(c.dir); err != nil {
		return errs.Failure(errs.CodeConfig, "failed to write site.toml", err)
	}
	if c.opts.NoHistory {
		return e.commitInitial(ctx, c)
	}
	// Clone replays the entire history up to the sync time: zero `since` =
	// no lower bound. Later Versions belong to the next pull.
	return e.reconstructHistory(ctx, historyRun{
		dir:           c.dir,
		siteURL:       c.siteURL,
		frappeVersion: c.frappeVersion,
		modulesFile:   c.modulesFile,
		fetcher:       c.fetcher,
		result:        c.result,
		until:         c.syncedAt,
	})
}

// commitInitial stages everything and records it as the clone's one
// commit.
func (e *engine) commitInitial(ctx context.Context, c *cloneJob) error {
	e.step("Creating initial commit...")
	if err := e.git.Run(ctx, c.dir, "add", "-A"); err != nil {
		return fmt.Errorf("failed to stage files: %w", err)
	}
	msg := fmt.Sprintf("Initial clone from %s\n\nFrappe version: %s\nEntities: %d",
		c.siteURL, c.frappeVersion, len(c.result.Entities))
	// An empty site leaves nothing to commit, which is fine.
	_ = e.git.Commit(ctx, c.dir, msg)
	return nil
}

// finish sets up the workspace, records the push baseline and reports what
// was cloned.
func (e *engine) finish(ctx context.Context, c *cloneJob) {
	// The workspace is set up after the last commit, so .gitignore and
	// .pre-commit-config.yaml stay untracked until the first pull.
	e.step("Initializing workspace...")
	if err := workspace.Init(c.dir); err != nil {
		e.warn("Workspace setup incomplete: %v", err)
	}
	e.step("Workspace initialized")

	// Everything in HEAD came from the site, so record it as the push baseline.
	// Without this, the first `weg remote push` diffs against the root commit
	// and replays the entire reconstructed history back at the site. The
	// clone is complete by now, so an interrupt does not skip it.
	e.savePushBaseline(context.WithoutCancel(ctx), c.dir)

	for _, line := range []string{
		"",
		fmt.Sprintf("Cloned to %s/", c.dir),
		"",
		fmt.Sprintf("  Entities: %d", len(c.result.Entities)),
		fmt.Sprintf("  Modules:  %d", len(modules(c.result.Entities))),
		"",
		"Next steps:",
		"  cd " + c.dir,
		"  weg remote status       # Check sync state",
		"  weg remote push         # Push local changes",
	} {
		e.step("%s", line)
	}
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
// the run before the reconcile commit and, on a pull, leaves the export at
// the commit it started from, so a rerun neither builds on a truncated
// replay nor commits its changes twice. The per-commit writer has already
// committed and written files by then, so they are rolled back. The
// fast-import writer changes the branch, the index and the working tree
// only in Finish: a replay stopped before it leaves nothing to roll back,
// and a Finish that fails after moving the branch moves it back and names
// the paths it changed, which are then restored.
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
	err := e.replayHistory(ctx, run, startHead, touched)
	var fallback *historyFallbackError
	if err == nil || startHead == "" || errors.As(err, &fallback) {
		return err
	}
	if len(touched) == 0 && e.git.Head(gitCtx, run.dir) == startHead {
		return err // stopped before writing anything
	}
	if rbErr := e.restoreExport(gitCtx, run.dir, startHead, touched); rbErr != nil {
		return fmt.Errorf("%w; restoring the export to %s also failed: %w", err, startHead, rbErr)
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

// replay is one run of replayHistory: what its steps work out for the
// steps after them.
type replay struct {
	historyRun
	touched map[string]bool // paths written or removed, relative to dir
	writer  replayWriter    // records the replayed commits
	tmpDir  string          // the staged version cache
	window  history.HistoryWindow

	local     localState        // a pull's local work not yet pushed
	committed map[string][]byte // a pull's committed export
	deletions []remote.VersionRecord
	plan      *history.StalePlan // what a pull removes
	commits   int                // replayed commits made
}

// touchExport records every path the reconcile writes: the entity files,
// modules.txt and site.toml.
func (r *replay) touchExport() {
	for _, ent := range r.result.Entities {
		// A refused path is never written, so there is nothing to restore.
		if export.CheckExportPath(ent.FilePath) == nil {
			r.touched[ent.FilePath] = true
		}
	}
	if rel, err := filepath.Rel(r.dir, r.modulesFile); err == nil {
		r.touched[filepath.ToSlash(rel)] = true
	}
	r.touched[".weg/site.toml"] = true
}

// replayHistory does the work of reconstructHistory on top of the commit
// start ("" for a clone), recording in touched every path (relative to
// run.dir) it writes or removes. Its git commands are not cancelled with
// ctx; see reconstructHistory.
func (e *engine) replayHistory(ctx context.Context, run historyRun, start string, touched map[string]bool) error {
	gitCtx := context.WithoutCancel(ctx)
	r := &replay{
		historyRun: run, touched: touched, tmpDir: filepath.Join(run.dir, export.VersionCacheDir),
		writer: e.newReplayWriter(run.dir, start, touched),
	}
	if err := e.replayWindow(ctx, r); err != nil {
		return err
	}
	if err := e.readStart(gitCtx, r); err != nil {
		return err
	}
	if err := e.fetchVersions(ctx, r); err != nil {
		return err
	}
	e.fetchDeletions(ctx, r)
	// A pull asks the site about every committed record the fetch does not
	// reproduce before anything is replayed: a deletion is replayed only
	// for a record the site confirms is gone (or exports again).
	if r.fromCommitted {
		r.plan = e.planStaleExport(ctx, r.committed, r.result, r.fetcher, r.local, r.deletions)
		r.deletions = r.plan.Deletions
	}
	// Determine which DocType histories are in scope.
	customDoctypes, err := r.fetcher.ResolveCustomDoctypes(ctx, r.tmpDir, customDoctypeSet(r.result.Entities))
	if err != nil {
		return fmt.Errorf("failed to resolve custom doctypes: %w", err)
	}
	hist, err := e.replayCommits(ctx, gitCtx, r, customDoctypes)
	if err != nil {
		return err
	}
	e.reportReplay(hist)
	return e.reconcile(gitCtx, r, hist)
}

// replayWindow resolves the site's time zone and with it the window of
// Version records to replay. Version.creation is naive site-local time, so
// the window filter and the commit dates need the true offset. A clone
// replays everything, so a wrong zone only shifts commit dates. A pull's
// window would start hours off, replaying Versions the last pull covered
// (false reverts, duplicates) or skipping some: it stops before fetching
// anything, leaving the export and last_sync untouched.
func (e *engine) replayWindow(ctx context.Context, r *replay) error {
	loc, tzErr := r.fetcher.SiteLocation(ctx)
	switch {
	case tzErr != nil && !r.since.IsZero():
		return errs.Failure(errs.CodeFailure, "pull failed: cannot place last_sync in site time, "+
			"so the version window is unknown; nothing was replayed and last_sync is unchanged", tzErr)
	case tzErr != nil:
		e.warn("%v; treating site times as UTC, so commit dates may be off by the site's UTC offset", tzErr)
	default:
		e.step("Site time zone: %s", loc)
	}
	r.window = history.HistoryWindow{Since: r.since, Until: r.until, Location: loc}
	return nil
}

// readStart reads, for a pull, what local work is not yet pushed and the
// committed export. Both are read before the replay commits anything: the
// pull's own commits never count as local work, and what the pull removes
// is planned against the export as it was.
func (e *engine) readStart(gitCtx context.Context, r *replay) error {
	if !r.fromCommitted {
		return nil
	}
	r.local = readLocalState(gitCtx, e.git, r.dir)
	committed, err := export.ReadCommittedFiles(gitCtx, e.git, r.dir)
	if err != nil {
		return fmt.Errorf("failed to read the committed export: %w", err)
	}
	r.committed = committed
	return nil
}

// fetchVersions fetches the window's Version records to the staged cache
// in parallel, resuming from any cursors, and counts them as they come. If
// the fetch fails, the current state is committed as a snapshot instead.
func (e *engine) fetchVersions(ctx context.Context, r *replay) error {
	e.step("Fetching version history...")
	var mu sync.Mutex
	counts := map[string]int{}
	err := r.fetcher.FetchVersionsToDisk(ctx, r.tmpDir, r.window, func(dt string, n int) {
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
		r.touchExport()
		return e.snapshotAfterHistoryFailure(ctx, r.historyRun, r.local, r.committed, err)
	}
	return nil
}

// fetchDeletions reads the window's Deleted Document rows. Frappe writes
// no Version on delete; these rows say who deleted what, and when. They
// only credit and date a removal the site confirms: without them a
// confirmed deletion lands in the reconcile commit.
func (e *engine) fetchDeletions(ctx context.Context, r *replay) {
	deletions, err := r.fetcher.FetchDeletions(ctx, r.window)
	if err != nil {
		e.warn("Could not read the site's Deleted Document rows (%v); deletions land in the reconcile commit "+
			"instead of in commits by who deleted them", err)
		return
	}
	if len(deletions) > 0 {
		e.step("  fetched %d deleted documents", len(deletions))
	}
	r.deletions = deletions
}

// replayCommits replays the history forward into per-version commits,
// resolving author names so git blame shows who changed what.
func (e *engine) replayCommits(
	ctx, gitCtx context.Context, r *replay, customDoctypes map[string]bool,
) (*history.HistoryResult, error) {
	opts := history.HistoryOptions{Window: r.window, Deletions: r.deletions, Baseline: r.committed}
	users := func(emails []string) map[string]remote.UserInfo {
		e.step("Fetching user information...")
		u, err := r.fetcher.Client.GetUsers(context.WithoutCancel(ctx), emails)
		if err != nil {
			e.warn("Could not resolve author names (using emails): %v", err)
			return nil
		}
		return u
	}
	e.step("Reconstructing history...")
	hist, err := r.fetcher.StreamHistory(r.tmpDir, customDoctypes, r.result.Entities, users, opts,
		func(c history.ReconstructedCommit) error { return e.replayCommit(ctx, gitCtx, r, c) })
	if err != nil {
		if abortErr := r.writer.Abort(gitCtx); abortErr != nil {
			err = errors.Join(err, abortErr)
		}
	} else {
		var paths []string
		paths, err = r.writer.Finish(gitCtx)
		for _, p := range paths {
			r.touched[p] = true
		}
	}
	if err != nil {
		return nil, fmt.Errorf("history replay stopped after %d commits, before the reconcile commit: %w",
			r.commits, err)
	}
	return hist, nil
}

// replayCommit makes one replayed commit, unless ctx was cancelled, and
// warns when it removes a file with local work not yet pushed.
func (e *engine) replayCommit(ctx, gitCtx context.Context, r *replay, c history.ReconstructedCommit) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("interrupted: %w", err)
	}
	for _, p := range c.Removed {
		if r.local.changed[p] {
			e.warn("%s was deleted on the site (%s), so the pull removes it, but it had local changes "+
				"not yet pushed: uncommitted edits are gone from the working tree, "+
				"committed ones stay in git history", p, c.Author)
		}
	}
	rc, err := replayCommitOf(c)
	if err != nil {
		return err
	}
	made, err := r.writer.Commit(gitCtx, rc)
	if made {
		r.commits++
	}
	return err
}

// reportReplay reports the Version records the replay skipped or dropped.
func (e *engine) reportReplay(hist *history.HistoryResult) {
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
	n := len(hist.Dropped)
	if n == 0 {
		return
	}
	e.warn("Dropped %d version records that cannot be replayed:", n)
	for i, d := range hist.Dropped {
		if i == 10 {
			e.warn("  ... and %d more", n-i)
			break
		}
		e.warn("  %s", d)
	}
}

// reconcile brings the export to the authoritative current state in one
// final commit, then drops the staged cache.
func (e *engine) reconcile(gitCtx context.Context, r *replay, hist *history.HistoryResult) error {
	r.touchExport()
	if err := e.writeAllEntities(r.dir, r.result.Entities, r.modulesFile); err != nil {
		return err
	}
	if err := e.removeGone(gitCtx, r, hist); err != nil {
		return err
	}
	// Keep the workspace in step with the reconciled JSONs so the refreshed
	// files land in the same reconcile commit.
	e.refreshWorkspace(r.dir)
	if err := commitFinal(gitCtx, e.git, r.historyRun, "Weg <noreply@weg.io>",
		fmt.Sprintf("chore(sync): reconcile to current site state\n\nSource: %s", r.siteURL)); err != nil {
		return fmt.Errorf("reconcile commit: %w", err)
	}

	e.step("Reconstructed %d commits from version history", r.commits)

	// Success: drop the staging cache. One left behind only takes disk
	// space, and the next run replaces it, so a failure is ignored.
	_ = export.RemoveCache(r.dir)
	return nil
}

// removeGone removes what the site no longer has. A pull removes the
// planned files the replay has not removed already: a confirmed deletion
// with no Deleted Document row in the window, a module move's old path, a
// DocType that is no longer custom. A clone drops from HEAD what its
// replay wrote but the fetch no longer has, unless a module lookup failed.
func (e *engine) removeGone(gitCtx context.Context, r *replay, hist *history.HistoryResult) error {
	if r.fromCommitted {
		return e.removeExportFiles(gitCtx, r.dir, r.plan.Removals, r.touched)
	}
	if len(r.result.ModuleLookupFailed) > 0 {
		return nil
	}
	return e.dropFromHead(gitCtx, r, hist)
}

// dropFromHead removes from a clone's HEAD each document with history that
// the fetch no longer has: it was deleted or renamed away. Its history is
// kept. A document whose type's fetch was incomplete stays.
func (e *engine) dropFromHead(gitCtx context.Context, r *replay, hist *history.HistoryResult) error {
	currentPaths := entityPathSet(r.result.Entities)
	for p := range hist.SeenPaths {
		if currentPaths[p] {
			continue
		}
		if et, ok := history.EntityTypeOfPath(p); ok && len(r.result.Incomplete[et]) > 0 {
			continue
		}
		if err := export.CheckExportPath(p); err != nil {
			return err
		}
		r.touched[p] = true
		if err := e.git.Run(gitCtx, r.dir, "rm", "-q", "-f", "--ignore-unmatch", "--", p); err != nil {
			return err
		}
	}
	return nil
}

// applyReplayedCommit writes or removes a replayed commit's files and
// commits only those, with the commit's author and date: anything else
// already staged must not be credited to the site user. Every path is
// checked to stay inside the export before it is touched. It reports
// whether a commit was made (none when the files were already as replayed).
func applyReplayedCommit(
	ctx context.Context, git gitx.Git, dir string, c gitx.ReplayCommit, touched map[string]bool,
) (bool, error) {
	paths := append([]string(nil), c.Removed...)
	for _, w := range c.Writes {
		paths = append(paths, w.Path)
	}
	if len(paths) == 0 {
		return false, nil
	}
	for _, p := range paths {
		if err := export.CheckExportPath(p); err != nil {
			return false, err
		}
	}
	for _, w := range c.Writes {
		if w.Mode != gitx.ModeFile {
			return false, fmt.Errorf("refusing to write %s with mode %o: a replay writes only plain files", w.Path, w.Mode)
		}
	}
	if err := stageReplayedCommit(ctx, git, dir, c, touched); err != nil {
		return false, err
	}
	staged, err := git.HasStaged(ctx, dir, paths...)
	if err != nil || !staged {
		return false, err
	}
	if err := git.CommitAuthored(ctx, dir, c.Author, c.Date, c.Message, paths...); err != nil {
		return false, fmt.Errorf("commit %s (%s): %w", strings.Join(paths, ", "), c.Label, err)
	}
	return true, nil
}

// stageReplayedCommit removes a replayed commit's removed files and writes
// and stages its files, recording each in touched.
func stageReplayedCommit(
	ctx context.Context, git gitx.Git, dir string, c gitx.ReplayCommit, touched map[string]bool,
) error {
	if len(c.Removed) > 0 {
		for _, p := range c.Removed {
			touched[p] = true
		}
		args := append([]string{"rm", "-q", "-f", "--ignore-unmatch", "--"}, c.Removed...)
		if err := git.Run(ctx, dir, args...); err != nil {
			return err
		}
	}
	for _, w := range c.Writes {
		touched[w.Path] = true
		if err := export.WriteFile(dir, w.Path, w.Data); err != nil {
			return err
		}
		if err := git.Run(ctx, dir, "add", "--", w.Path); err != nil {
			return err
		}
	}
	return nil
}

// removeExportFiles removes the given files from the index and the working
// tree, recording them in touched (when given), and prints them. A file
// already gone (a replayed deletion removed it) is skipped.
func (e *engine) removeExportFiles(
	ctx context.Context, dir string, planned []history.Removal, touched map[string]bool,
) error {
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
func (e *engine) planStaleExport(
	ctx context.Context, committed map[string][]byte, result *remote.FetchResult,
	fetcher *history.Fetcher, local localState, deletions []remote.VersionRecord,
) *history.StalePlan {
	for et, docs := range result.Incomplete {
		e.warn("Could not read %d %s documents, so no %s file is removed: %s",
			len(docs), et, et, strings.Join(docs, "; "))
	}
	if n := len(result.ModuleLookupFailed); n > 0 {
		e.warn("Could not read the module of %d DocTypes, so no file is removed: %s",
			n, strings.Join(result.ModuleLookupFailed, "; "))
	}
	ev := history.StaleEvidence{
		Committed: committed, Local: local.changed, HasBaseline: local.hasBaseline, Deletions: deletions,
	}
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
	if base, ok := export.ReadPushBaseline(dir); ok && base != "" {
		if !git.IsCommit(ctx, dir, base) {
			st.err = fmt.Errorf("the push baseline %s in .weg/last_push_commit is not a commit here", base)
			return st
		}
		st.hasBaseline = true
		revs = append(revs, []string{base, "HEAD"})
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

// snapshotAfterHistoryFailure commits the current state as one snapshot when
// the version history could not be fetched, then returns an error so the run
// still exits non-zero. The staged cache is kept for a resume.
func (e *engine) snapshotAfterHistoryFailure(
	ctx context.Context, run historyRun, local localState, committed map[string][]byte, fetchErr error,
) error {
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
	restore, remove := splitTouched(out, touched)
	if len(restore) > 0 {
		if err := e.git.CheckoutPaths(ctx, dir, startHead, restore); err != nil {
			return err
		}
	}
	return e.removeAdded(ctx, dir, remove)
}

// splitTouched sorts the touched paths into those the NUL-separated tree
// listing holds, to restore, and the rest, to remove, each list sorted.
func splitTouched(tree []byte, touched map[string]bool) (restore, remove []string) {
	inHead := make(map[string]bool)
	for _, p := range strings.Split(string(tree), "\x00") {
		inHead[p] = true
	}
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
	return restore, remove
}

// removeAdded removes paths a failed pull added from the index and the
// working tree. A file left behind is reported.
func (e *engine) removeAdded(ctx context.Context, dir string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	if err := e.git.RunPaths(ctx, dir, paths, "rm", "-q", "--cached", "--ignore-unmatch"); err != nil {
		return err
	}
	for _, p := range paths {
		if err := export.RemoveLeftover(dir, p); err != nil {
			e.warn("Could not remove %s left by the failed pull: %v", p, err)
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

// savePushBaseline records the HEAD of the export at dir as its push
// baseline. An unborn HEAD records nothing, and a failed write is reported:
// the clone itself succeeded.
func (e *engine) savePushBaseline(ctx context.Context, dir string) {
	head := e.git.Head(ctx, dir)
	if head == "" {
		return
	}
	if err := export.WritePushBaseline(dir, head); err != nil {
		e.warn("Could not record the push baseline: %v", err)
	}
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

	if err := export.WriteModules(modulesFile, mods); err != nil {
		return fmt.Errorf("failed to write %s: %w", modulesFile, err)
	}
	if len(failed) > 0 {
		return fmt.Errorf("failed to write %d entities: %s", len(failed), strings.Join(failed, ", "))
	}
	return nil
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
