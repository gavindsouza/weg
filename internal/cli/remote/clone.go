package remote

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/remote/pull"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

// CloneOptions holds what a clone runs with: the streams, the git Runner,
// the environment its credentials are resolved from, the chatter the
// output flags allow, the arguments and the flag values.
type CloneOptions struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Getenv  func(string) string
	Chatter func() cmdutil.Chatter

	Args           []string
	APIKey         string
	APISecret      string
	Modules        string
	Exclude        string
	NonInteractive bool
	NoHistory      bool
}

// NewCmdClone returns the clone command. runF replaces the clone itself,
// for tests of the flags; nil runs the clone.
func NewCmdClone(f *cmdutil.Factory, runF func(*CloneOptions) error) *cobra.Command {
	opts := &CloneOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv, Chatter: f.Chatter}
	cmd := &cobra.Command{
		Use:   "clone <url> [directory]",
		Short: "Clone a remote site's customizations",
		Long: fmt.Sprintf(`Clone a remote Frappe site's customizations to a local git-backed directory.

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
  - Flow Agents, Tools, Triggers and Skills (Frappe %s and later)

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
  weg clone https://mysite.frappe.cloud --modules=Custom,Selling`, flowMinimum()),
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Args = args
			if runF != nil {
				return runF(opts)
			}
			return runClone(cmd, opts)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&opts.APIKey, "api-key", "", "API key for authentication")
	fl.StringVar(&opts.APISecret, "api-secret", "", "API secret for authentication")
	fl.StringVar(&opts.Modules, "modules", "",
		"Comma-separated modules to export (saved as [scope] modules in .weg/site.toml)")
	fl.StringVar(&opts.Exclude, "exclude", "", "Comma-separated list of entity types to exclude")
	fl.BoolVar(&opts.NonInteractive, "non-interactive", false, "Skip interactive prompts")
	fl.BoolVar(&opts.NoHistory, "no-history", false, "Skip version history (faster, single commit)")
	_ = cmd.RegisterFlagCompletionFunc("exclude", completeEntityTypes)
	return cmd
}

// flowMinimum is the first Frappe version with the Flow doctypes, as
// versions.toml records it, for the help text.
func flowMinimum() string {
	v, err := compat.FeatureMinimum("flow")
	if err != nil {
		return "16"
	}
	return v
}

func runClone(cmd *cobra.Command, opts *CloneOptions) error {
	sink := newStderrSink(opts.IO, opts.Chatter())
	return pull.Clone(cmd.Context(), opts.Args, pull.CloneOptions{
		APIKey:         opts.APIKey,
		APISecret:      opts.APISecret,
		Modules:        opts.Modules,
		Exclude:        opts.Exclude,
		NonInteractive: opts.NonInteractive,
		NoHistory:      opts.NoHistory,
		Events:         sink,
		Prompt:         newStdinPrompter(opts.IO),
		Runner:         opts.Runner,
		Creds:          creds.ForEnv(opts.Getenv, sink.warn),
	})
}

// completeEntityTypes offers every entity type weg exports for the
// comma-separated --exclude list: the types already listed are kept as the
// prefix and not offered again.
func completeEntityTypes(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	prefix := ""
	if i := strings.LastIndex(toComplete, ","); i >= 0 {
		prefix = toComplete[:i+1]
	}
	listed := strings.Split(prefix, ",")
	var out []string
	for _, def := range site.Entities() {
		name := string(def.Type)
		if def.Shipped && !slices.Contains(listed, name) {
			out = append(out, prefix+name+"\t"+def.Label)
		}
	}
	return out, cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveNoSpace
}
