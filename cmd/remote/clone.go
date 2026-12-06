/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package remote

import (
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/remote/pull"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/spf13/cobra"
)

var (
	cloneAPIKey         string
	cloneAPISecret      string
	cloneModules        string
	cloneExclude        string
	cloneNonInteractive bool
	cloneNoHistory      bool
)

var cloneCmd = &cobra.Command{
	Use:   "clone <url> [directory]",
	Short: "Clone a remote site's customizations",
	Long: `Clone a remote Frappe site's customizations to a local git-backed directory.

This creates a local directory that mirrors the site's customization structure,
enabling local file editing, version control via git, and team collaboration.

The clone includes:
  - Custom DocTypes
  - Custom Fields (user-created, not system-generated)
  - Property Setters
  - Client Scripts
  - Server Scripts
  - Custom Reports
  - Custom Print Formats
  - Workflows
  - Notifications
  - Letter Heads
  - Flow Agents, Tools, Triggers and Skills (Frappe 16.60.0 and later)

Each document's version history becomes git commits holding the whole
document, on the site branch weg/site/<name>, which is checked out as your
branch. --modules saves [scope] modules in .weg/site.toml; a module the site
does not have exits 2. See docs/remote.md.

Authentication can be provided via:
  - Environment variables: WEG_API_KEY and WEG_API_SECRET
  - Command flags: --api-key and --api-secret
  - Interactive prompt during clone

Examples:
  weg clone https://mysite.frappe.cloud
  weg clone https://mysite.frappe.cloud mysite
  weg clone https://mysite.frappe.cloud --api-key=KEY --api-secret=SECRET
  weg clone https://mysite.frappe.cloud --modules=Custom,Selling`,
	Args: cobra.RangeArgs(1, 2),
	RunE: runClone,
}

func init() {
	cloneCmd.Flags().StringVar(&cloneAPIKey, "api-key", "", "API key for authentication")
	cloneCmd.Flags().StringVar(&cloneAPISecret, "api-secret", "", "API secret for authentication")
	cloneCmd.Flags().StringVar(&cloneModules, "modules", "", "Comma-separated modules to export (saved as [scope] modules in .weg/site.toml)")
	cloneCmd.Flags().StringVar(&cloneExclude, "exclude", "", "Comma-separated list of entity types to exclude")
	cloneCmd.Flags().BoolVar(&cloneNonInteractive, "non-interactive", false, "Skip interactive prompts")
	cloneCmd.Flags().BoolVar(&cloneNoHistory, "no-history", false, "Skip version history (faster, single commit)")
}

func runClone(cobraCmd *cobra.Command, args []string) error {
	ios := iostreams.System()
	return pull.Clone(cobraCmd.Context(), args, pull.CloneOptions{
		APIKey:         cloneAPIKey,
		APISecret:      cloneAPISecret,
		Modules:        cloneModules,
		Exclude:        cloneExclude,
		NonInteractive: cloneNonInteractive,
		NoHistory:      cloneNoHistory,
		Events:         newStderrSink(ios),
		Prompt:         newStdinPrompter(ios),
		Runner:         run.Exec{},
	})
}
