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

	"github.com/gavindsouza/weg/internal/creds"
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
// with NonInteractive. Runner starts git. Creds resolves the saved
// credentials and saves the ones the user agrees to keep; nil means
// creds.Default, whose notice becomes a warning.
type CloneOptions struct {
	APIKey, APISecret, Modules, Exclude string
	NonInteractive, NoHistory           bool
	Events                              Sink
	Prompt                              Prompter
	Runner                              run.Runner
	Creds                               *creds.Manager
}

// cloneJob is one clone in progress: what each step of Clone works out
// for the steps after it.
type cloneJob struct {
	opts CloneOptions

	siteURL  string // with its scheme settled
	siteHost string
	dir      string

	creds             *creds.Manager
	apiKey, apiSecret string
	fromStore         bool // the credentials came from the credentials file or the keyring
	saved             bool // the credentials were just saved to the store

	client        *remote.Client
	frappeVersion string
	config        *remote.SiteConfig
	site          siteRef

	fetcher  *history.Fetcher
	result   *remote.FetchResult
	syncedAt time.Time
}

// Clone clones a remote site's customizations into a new git-backed
// directory: args[0] is the site URL, args[1] the optional directory.
func Clone(ctx context.Context, args []string, opts CloneOptions) error {
	e := newEngine(opts.Events)
	e.git = gitx.New(opts.Runner)
	c, err := resolveSite(args)
	if err != nil {
		return err
	}
	c.opts = opts
	if err := e.prepareTarget(c.dir); err != nil {
		return err
	}
	if err := e.resolveCredentials(ctx, c); err != nil {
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
	e.finish(c)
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
// flags, WEG_API_KEY and WEG_API_SECRET, the credentials saved for the site
// (the credentials file, or the keyring it records), and a prompt. A
// keyring this session cannot use is an error before anything is asked.
func (e *engine) resolveCredentials(ctx context.Context, c *cloneJob) error {
	c.creds = e.credentials(c.opts.Creds)
	cred, err := c.creds.Lookup(ctx, creds.Request{
		Host: c.siteHost, Key: c.opts.APIKey, Secret: creds.Secret(c.opts.APISecret),
	})
	if err == nil {
		c.apiKey, c.apiSecret = cred.Key, cred.Secret.Reveal()
		if cred.Source == creds.SourceFile || cred.Source == creds.SourceKeyring {
			c.fromStore = true
			e.step("Using saved credentials for %s", c.siteHost)
		}
		return nil
	}
	if ce, ok := errors.AsType[*errs.Error](err); !ok || ce.Code != errs.CodeNoCredentials {
		return err
	}
	c.apiKey, c.apiSecret = c.opts.APIKey, c.opts.APISecret
	if c.apiKey == "" {
		c.apiKey = os.Getenv(creds.EnvKeyVar)
	}
	if c.apiSecret == "" {
		c.apiSecret = os.Getenv(creds.EnvSecretVar)
	}
	if err := e.promptCredentials(c); err != nil {
		return err
	}
	if c.apiKey == "" || c.apiSecret == "" {
		return errs.Usage(errs.CodeNoCredentials, "invalid credentials: API key and secret are required")
	}
	return nil
}

// credentials returns m, or the process's Manager reporting its notice as
// a warning when m is nil.
func (e *engine) credentials(m *creds.Manager) *creds.Manager {
	if m != nil {
		return m
	}
	return creds.Default(func(line string) { e.warn("%s", line) })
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
		return remote.Classify("connect", err)
	}
	e.step("Connected")
	return e.offerToSave(ctx, c)
}

// offerToSave asks whether to save credentials that did not come from the
// store there, when the clone can ask, and says where they were saved. A
// failed save is reported and the clone goes on.
func (e *engine) offerToSave(ctx context.Context, c *cloneJob) error {
	if c.fromStore || c.opts.NonInteractive || c.opts.Prompt == nil {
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
	saved, err := c.creds.Save(ctx, c.siteHost, c.apiKey, creds.Secret(c.apiSecret))
	if err != nil {
		e.warn("Failed to save credentials: %v", err)
		return nil
	}
	c.saved = true
	e.step("%s", saved.String())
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

// excludeEntities turns off the sync of each kind in the comma-separated
// list. --exclude accepts every entity type the registry declares and
// ignores any other kind.
func excludeEntities(settings *remote.EntitySyncSettings, list string) {
	for _, kind := range strings.Split(list, ",") {
		if def, ok := remote.Lookup(remote.EntityType(strings.TrimSpace(kind))); ok {
			*def.Setting(settings) = false
		}
	}
}

// initExport creates the export directory and its git repository, names
// its site branch and, unless the store holds them, writes the credentials
// in .weg/credentials.toml, which the site branch's .weg/.gitignore keeps
// untracked: a pull in the export finds stored credentials by the site's
// host. Nothing else is written before the site branch is merged in, since
// the merge refuses any untracked file at one of its paths.
func (e *engine) initExport(ctx context.Context, c *cloneJob) error {
	if err := export.Create(c.dir); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}
	e.step("Initializing git repository...")
	if err := e.git.Run(ctx, c.dir, "init"); err != nil {
		return fmt.Errorf("failed to initialize git: %w", err)
	}
	site, err := e.newSiteRef(ctx, c.dir, c.config)
	if err != nil {
		return err
	}
	c.site = site
	if !c.fromStore && !c.saved {
		if err := c.creds.SaveExport(c.dir, c.apiKey, creds.Secret(c.apiSecret)); err != nil {
			return errs.Failure(errs.CodeConfig, "failed to write credentials", err)
		}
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
		return remote.Classify("fetch customizations", err)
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

// record records the fetch on the site branch and checks it out. Without
// history it is one commit; with it the version history is replayed commit
// by commit and closed by the reconcile commit. Either way the last commit
// records the sync time in site.toml.
func (e *engine) record(ctx context.Context, c *cloneJob) error {
	if c.opts.NoHistory {
		return e.commitInitial(ctx, c)
	}
	// Clone replays the entire history up to the sync time: zero `since` =
	// no lower bound. Later Versions belong to the next pull.
	return e.reconstructHistory(ctx, historyRun{
		dir:           c.dir,
		siteURL:       c.siteURL,
		frappeVersion: c.frappeVersion,
		config:        c.config,
		site:          c.site,
		fetcher:       c.fetcher,
		result:        c.result,
		until:         c.syncedAt,
	})
}

// commitInitial records the fetch as the clone's one commit.
func (e *engine) commitInitial(ctx context.Context, c *cloneJob) error {
	e.step("Creating initial commit...")
	msg := fmt.Sprintf("Initial clone from %s\n\nFrappe version: %s\nEntities: %d",
		c.siteURL, c.frappeVersion, len(c.result.Entities))
	state := siteState{entities: c.result.Entities, config: c.config, until: c.syncedAt, clone: true}
	_, err := e.commitSnapshot(ctx, c.dir, c.site, state, msg, true)
	return err
}

// commitSnapshot records state as one commit with msg on the site branch
// and lands it, and reports whether it made one: none when state is what
// the site branch holds already.
func (e *engine) commitSnapshot(
	ctx context.Context, dir string, s siteRef, state siteState, msg string, clone bool,
) (bool, error) {
	rc, err := state.commit("", msg)
	if err != nil {
		return false, err
	}
	w := e.writer(dir, s)
	made, err := w.Commit(ctx, rc)
	if err != nil {
		return false, errors.Join(err, w.Discard(ctx))
	}
	return made, e.land(ctx, dir, s, w, clone)
}

// finish sets up the workspace and reports what was cloned.
func (e *engine) finish(c *cloneJob) {
	// The workspace is set up after the site branch is checked out, so
	// .gitignore and .pre-commit-config.yaml stay untracked.
	e.step("Initializing workspace...")
	if err := workspace.Init(c.dir); err != nil {
		e.warn("Workspace setup incomplete: %v", err)
	}
	e.step("Workspace initialized")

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
	config        *remote.SiteConfig // what the reconcile commit records in site.toml
	site          siteRef            // where the replay goes
	fetcher       *history.Fetcher
	result        *remote.FetchResult

	// since/until bound the replayed Version records: zero since replays the
	// whole history (clone), a non-zero since only what is newer (pull).
	since, until time.Time

	// fromCommitted starts each document's replay from its file on the site
	// branch (pull); otherwise documents are replayed from nothing (clone).
	fromCommitted bool

	// recordSync runs right before commitFinal stages the final commit. The
	// returned restore puts the previous value back if that commit fails.
	// May be nil.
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
// Every commit goes to the site branch through one fast-import stream; the
// reconcile commit, last in it, captures the current-state changes not
// attributable to a Version record, so nothing is dropped. Only once the
// whole stream is in does the site branch move and get merged in, so a run
// that fails or is interrupted before then leaves the export as it was and
// a rerun replays the same window.
//
// If the version history cannot be fetched, the current state is committed
// as a single snapshot (so the working tree is usable) and an error is still
// returned: the run exits non-zero so automation notices that no per-change
// history was recorded for the window.
func (e *engine) reconstructHistory(ctx context.Context, run historyRun) error {
	// Ctrl-C or SIGTERM stops the run at the next commit boundary, so the
	// stream is discarded instead of the process dying mid-replay.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Git runs to completion even after an interrupt, so it leaves no lock
	// or half-written ref behind.
	gitCtx := context.WithoutCancel(ctx)

	r := &replay{
		historyRun: run, tmpDir: filepath.Join(run.dir, export.VersionCacheDir),
		writer: e.writer(run.dir, run.site), replayed: map[string]bool{},
	}
	err := e.replayHistory(ctx, r)
	var fallback *historyFallbackError
	if err != nil && !errors.As(err, &fallback) {
		if discardErr := r.writer.Discard(gitCtx); discardErr != nil {
			err = errors.Join(err, discardErr)
		}
		return err
	}
	if landErr := e.land(gitCtx, run.dir, run.site, r.writer, !run.fromCommitted); landErr != nil {
		return landErr
	}
	e.reportRemovals(r.removals)
	if run.fromCommitted {
		// Keep the workspace in step with the merged JSONs.
		e.refreshWorkspace(run.dir)
	}
	if fallback != nil {
		e.warn("history-fallback: committed the current state as a single snapshot; %s", fallback.retry)
		return err
	}
	e.step("Reconstructed %d commits from version history", r.commits)
	return nil
}

// historyFallbackError reports that the version history was unavailable and
// the current state was committed as a snapshot instead. The snapshot is
// kept: only the history is missing.
type historyFallbackError struct {
	err   error
	retry string // what the user can do about the missing history
}

func (e *historyFallbackError) Error() string {
	return "version history unavailable; committed a snapshot without per-change history: " + e.err.Error()
}
func (e *historyFallbackError) Unwrap() error { return e.err }

// replay is one run of replayHistory: what its steps work out for the
// steps after them.
type replay struct {
	historyRun
	writer replayWriter // records the commits on the site branch
	tmpDir string       // the staged version cache
	window history.HistoryWindow

	local     localState        // a pull's local work not yet pushed
	committed map[string][]byte // a pull's export at the site branch's start
	deletions []remote.VersionRecord
	plan      *history.StalePlan // what a pull removes
	commits   int                // replayed commits made

	// replayed says, for each path a replayed commit wrote or removed,
	// whether the replay left a file there.
	replayed map[string]bool
	// removals are the files the closing commit removes, reported once the
	// pull has landed.
	removals []history.Removal
}

// replayHistory does the work of reconstructHistory: everything up to and
// including the stream's last commit. Its git commands are not cancelled
// with ctx; see reconstructHistory.
func (e *engine) replayHistory(ctx context.Context, r *replay) error {
	gitCtx := context.WithoutCancel(ctx)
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
// export at the site branch's start, which the replay builds on and what
// the pull removes is planned against.
func (e *engine) readStart(gitCtx context.Context, r *replay) error {
	if !r.fromCommitted {
		return nil
	}
	r.local = readLocalState(gitCtx, e.git, r.dir, r.site)
	committed, err := export.ReadCommittedFilesAt(gitCtx, e.git, r.dir, r.site.start)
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
		return e.snapshotAfterHistoryFailure(ctx, r, err)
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
	if err == nil && ctx.Err() != nil {
		// A window that replayed nothing never reached replayCommit's check,
		// so without this the reconcile commit would still be made.
		return nil, fmt.Errorf("interrupted before the reconcile commit (rerun to replay the window): %w", ctx.Err())
	}
	if err != nil {
		// fast-import keeps nothing of a stream that does not end cleanly.
		return nil, fmt.Errorf("history replay failed after streaming %d commits; none were kept: %w", r.writer.Made(), err)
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
			e.warn("%s was deleted on the site (%s), so the pull removes it, but it has local changes "+
				"not yet pushed: uncommitted ones stop the pull, and committed ones conflict with the removal "+
				"when the site branch is merged", p, c.Author)
		}
	}
	rc, err := replayCommitOf(c)
	if err != nil {
		return err
	}
	made, err := r.writer.Commit(gitCtx, rc)
	if err != nil {
		return err
	}
	if made {
		r.commits++
	}
	for _, p := range rc.Removed {
		r.replayed[p] = false
	}
	for _, w := range rc.Writes {
		r.replayed[w.Path] = true
	}
	return nil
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

// reconcileMessage is the reconcile commit's message for the site at url.
func reconcileMessage(url string) string {
	return fmt.Sprintf("chore(sync): reconcile to current site state\n\nSource: %s", url)
}

// reconcile closes the stream with the reconcile commit: the site's current
// state, by Weg, with what the site no longer has removed.
func (e *engine) reconcile(gitCtx context.Context, r *replay, hist *history.HistoryResult) error {
	state := siteState{entities: r.result.Entities, config: r.config, until: r.until, clone: !r.fromCommitted}
	if r.fromCommitted {
		r.removals = r.present(r.plan.Removals)
	} else if len(r.result.ModuleLookupFailed) == 0 {
		state.removed = dropFromHead(r, hist)
	}
	for _, rm := range r.removals {
		state.removed = append(state.removed, rm.Path)
	}
	rc, err := state.commit("Weg <noreply@weg.io>", reconcileMessage(r.siteURL))
	if err != nil {
		return fmt.Errorf("reconcile commit: %w", err)
	}
	if _, err := r.writer.Commit(gitCtx, rc); err != nil {
		return fmt.Errorf("history replay failed after streaming %d commits; none were kept: reconcile commit: %w",
			r.writer.Made(), err)
	}
	return nil
}

// present returns the planned removals of files the replay left in place:
// a replayed deletion may have removed one already.
func (r *replay) present(planned []history.Removal) []history.Removal {
	var out []history.Removal
	for _, rm := range planned {
		there, replayed := r.replayed[rm.Path]
		if !replayed {
			_, there = r.committed[rm.Path]
		}
		if there {
			out = append(out, rm)
		}
	}
	return out
}

// dropFromHead returns the documents with history a clone's replay wrote
// that the fetch no longer has: they were deleted or renamed away. Their
// history is kept. A document whose type's fetch was incomplete stays.
func dropFromHead(r *replay, hist *history.HistoryResult) []string {
	currentPaths := entityPathSet(r.result.Entities)
	var gone []string
	for p := range hist.SeenPaths {
		if currentPaths[p] {
			continue
		}
		if et, ok := history.EntityTypeOfPath(p); ok && len(r.result.Incomplete[et]) > 0 {
			continue
		}
		gone = append(gone, p)
	}
	sort.Strings(gone)
	return gone
}

// reportRemovals prints the files a pull removed because the site no
// longer has them.
func (e *engine) reportRemovals(removals []history.Removal) {
	if len(removals) == 0 {
		return
	}
	e.step("Removed %d files the site no longer has:", len(removals))
	for _, r := range removals {
		e.step("  - %s (%s)", r.Path, r.Reason)
	}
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
	hasBaseline bool            // the site branch's start is a known site state
	err         error           // the local work cannot be told
}

// readLocalState returns the paths under dir (relative to it) with local
// work a push has yet to send: what HEAD changed since the site branch's
// start, and what is not committed.
func readLocalState(ctx context.Context, git gitx.Git, dir string, s siteRef) localState {
	st := localState{changed: make(map[string]bool), hasBaseline: s.baseline, err: s.err}
	if st.err != nil || git.Head(ctx, dir) == "" {
		return st
	}
	revs := [][]string{{"HEAD"}}
	if s.start != "" {
		revs = append(revs, []string{s.start, "HEAD"})
	}
	for _, r := range revs {
		out, err := git.DiffNameOnly(ctx, dir, "", r...)
		if err != nil {
			st.err = errs.Failure(errs.CodeGit, "git diff failed: could not list local changes", err)
			return st
		}
		for _, p := range nulSplit(out) {
			st.changed[p] = true
		}
	}
	return st
}

// snapshotAfterHistoryFailure commits the current state as one snapshot when
// the version history could not be fetched, then returns an error so the run
// still exits non-zero. The staged cache is kept for a resume.
func (e *engine) snapshotAfterHistoryFailure(ctx context.Context, r *replay, fetchErr error) error {
	e.warn("history-fallback: version history could not be fetched: %v", fetchErr)
	state := siteState{entities: r.result.Entities, config: r.config, until: r.until, clone: !r.fromCommitted}
	if r.fromCommitted {
		plan := e.planStaleExport(ctx, r.committed, r.result, r.fetcher, r.local, nil)
		r.removals = r.present(plan.Removals)
		for _, rm := range r.removals {
			state.removed = append(state.removed, rm.Path)
		}
	}
	var msg, retry string
	if !r.fromCommitted {
		msg = fmt.Sprintf("Initial clone from %s\n\nFrappe version: %s\nEntities: %d (history pending)",
			r.siteURL, r.frappeVersion, len(r.result.Entities))
		retry = "rerun clone to resume the history"
	} else {
		msg = fmt.Sprintf("chore(sync): snapshot pull from %s\n\nEntities: %d (history pending)",
			r.siteURL, len(r.result.Entities))
		retry = "the site changes in this window are committed without per-change history"
	}
	rc, err := state.commit("", msg)
	if err == nil {
		// Git is not cancelled with ctx; see reconstructHistory.
		_, err = r.writer.Commit(context.WithoutCancel(ctx), rc)
	}
	if err != nil {
		return fmt.Errorf("snapshot commit after history failure: %w", err)
	}
	return &historyFallbackError{err: fetchErr, retry: retry}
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

// formatGitDate formats a replayed commit's time for git --date, keeping
// the site's UTC offset. A zero time (unparseable creation) yields "" so git
// uses the current time.
func formatGitDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}
