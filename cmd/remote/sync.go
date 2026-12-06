/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package remote

import (
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/creds"
	wegerrors "github.com/gavindsouza/weg/internal/errors"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/history"
	"github.com/gavindsouza/weg/internal/remote/pull"
	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/spf13/cobra"
)

var (
	syncMessage string
	syncDryRun  bool
)

var syncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Bidirectional sync with the remote site",
	Long: `Sync local changes with the remote Frappe site.

This command:
  1. Pulls remote changes first (to avoid conflicts)
  2. Commits local changes with the provided message
  3. Pushes local changes to the remote site

This is the recommended workflow for making changes:
  1. Edit files locally
  2. Run 'weg sync -m "description"'

Examples:
  weg sync -m "Add priority field to Todo"
  weg sync --dry-run      # Preview changes`,
	RunE: runSync,
}

func init() {
	syncCmd.Flags().StringVarP(&syncMessage, "message", "m", "", "Commit message for local changes")
	syncCmd.Flags().BoolVar(&syncDryRun, "dry-run", false, "Preview changes without syncing")
}

func runSync(cobraCmd *cobra.Command, args []string) error {
	// Check if we're in a remote site directory
	if !remote.IsRemoteSite(".") {
		return wegerrors.NotFound("remote clone", ".weg/site.toml")
	}

	// Load config and credentials
	config, err := remote.LoadSiteConfig(".")
	if err != nil {
		return wegerrors.Config("site.toml", "read", err)
	}

	cred, err := creds.Default(nil).Lookup(cobraCmd.Context(),
		creds.Request{Host: remote.ExtractHost(config.Site.URL), ExportDir: "."})
	if err != nil {
		return wegerrors.Config("credentials", "read", err)
	}

	// Check for local changes
	gitStatus := exec.Command("git", "status", "--porcelain")
	statusOutput, _ := gitStatus.Output()
	hasLocalChanges := len(strings.TrimSpace(string(statusOutput))) > 0

	if hasLocalChanges && syncMessage == "" && !syncDryRun {
		return wegerrors.Validation("changes", "local changes detected; provide a commit message with -m \"message\"")
	}

	if syncDryRun {
		output.Print("Dry run mode - no changes will be made")
		output.Print("")
	}

	// Connect
	output.Infof("Connecting to %s...\n", config.Site.URL)
	client := remote.NewClient(config.Site.URL, cred.Key, cred.Secret.Reveal())
	if err := client.Ping(cobraCmd.Context()); err != nil {
		return fmt.Errorf("failed to connect: %w", err)
	}
	output.Print("Connected")

	// Step 1: Commit local changes FIRST (before pull overwrites them)
	if hasLocalChanges {
		output.Print("\n[1/3] Committing local changes...")

		if !syncDryRun {
			// Stage all changes
			gitAdd := exec.Command("git", "add", "-A")
			if err := gitAdd.Run(); err != nil {
				return fmt.Errorf("failed to stage changes: %w", err)
			}

			// Commit
			commitMsg := syncMessage
			if commitMsg == "" {
				commitMsg = fmt.Sprintf("Sync with %s at %s",
					config.Site.URL, time.Now().Format("2006-01-02 15:04"))
			}
			gitCommit := exec.Command("git", "commit", "-m", commitMsg)
			if err := gitCommit.Run(); err != nil {
				// Might fail if nothing to commit, that's ok
			} else {
				output.Printf("  Committed: %s", commitMsg)
			}
		} else {
			output.Printf("  Would commit: %s", syncMessage)
		}
	} else {
		output.Print("\n[1/3] No local changes to commit")
	}

	// Step 2: Push local changes to remote
	output.Print("\n[2/3] Pushing to remote...")

	var pushFailed int
	if syncDryRun {
		entities, _ := findLocalEntities(".")
		output.Printf("  Would push %d entities", len(entities))
	} else {
		entities, err := findLocalEntities(".")
		if err != nil {
			return fmt.Errorf("failed to find entities: %w", err)
		}

		var stats pushStats
		for _, e := range entities {
			s, err := pushEntity(client, e, false)
			stats.add(s)
			if err != nil {
				output.Errorf("Failed: %s - %v", e.name, err)
				pushFailed++
			}
		}
		output.Printf("  Pushed: %d, Up-to-date: %d, Failed: %d",
			stats.created+stats.updated, stats.skipped, pushFailed)
	}

	// Step 3: Pull remote changes (to get any other changes from remote)
	output.Print("\n[3/3] Pulling remote changes...")
	fetcher := history.NewFetcher(client, config)
	result, err := fetcher.FetchAll(cobraCmd.Context())
	if err != nil {
		return fmt.Errorf("failed to fetch: %w", err)
	}

	if !syncDryRun {
		for _, entity := range result.Entities {
			if err := export.WriteEntity(".", entity); err != nil {
				output.Errorf("Failed to write %s: %v", entity.Name, err)
			}
		}

		// Keep the workspace in step with the freshly-written JSONs
		pull.RefreshWorkspaceAfterPull(".", newStderrSink(iostreams.System()))

		// Commit pulled changes if any
		gitStatus = exec.Command("git", "status", "--porcelain")
		statusOutput, _ = gitStatus.Output()
		if len(statusOutput) > 0 {
			gitAdd := exec.Command("git", "add", "-A")
			gitAdd.Run()
			gitCommit := exec.Command("git", "commit", "-m", fmt.Sprintf("Pull from %s", config.Site.URL))
			gitCommit.Run()
		}

		// Update sync timestamp
		config.Sync.LastSync = time.Now()
		if err := config.Save("."); err != nil {
			return wegerrors.Config("site.toml", "write", err)
		}
	}
	output.Printf("  Fetched %d entities", len(result.Entities))

	output.Print("")

	if pushFailed > 0 {
		output.Printf("Sync completed with %d failures", pushFailed)
		return wegerrors.Operation("sync", fmt.Sprintf("%d entities failed", pushFailed), nil)
	}

	output.Print("Sync complete")
	return nil
}
