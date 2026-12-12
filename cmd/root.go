/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package cmd

import (
	"fmt"
	"os"
	"sync"

	"github.com/gavindsouza/weg/internal/build"
	cliapptest "github.com/gavindsouza/weg/internal/cli/apptest"
	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	clidb "github.com/gavindsouza/weg/internal/cli/db"
	clidoc "github.com/gavindsouza/weg/internal/cli/doc"
	clienv "github.com/gavindsouza/weg/internal/cli/env"
	cliproject "github.com/gavindsouza/weg/internal/cli/project"
	cliremote "github.com/gavindsouza/weg/internal/cli/remote"
	cliself "github.com/gavindsouza/weg/internal/cli/self"
	cliservices "github.com/gavindsouza/weg/internal/cli/services"
	clishell "github.com/gavindsouza/weg/internal/cli/shell"
	clisite "github.com/gavindsouza/weg/internal/cli/site"
	cliversion "github.com/gavindsouza/weg/internal/cli/version"
	internalconfig "github.com/gavindsouza/weg/internal/config"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/gavindsouza/weg/internal/prompt"

	"github.com/spf13/cobra"
)

// Global flags
var (
	verboseCount    int    // Track -v flags (supports -v, -vv, -vvv)
	logLevel        string // --log-level flag
	quiet           bool
	yes             bool
	configPath      string
	chdir           string
	outputFormat    string // --output flag
	debugCategories string // --debug-categories flag

	// Backward compatibility: verbose is derived from verboseCount
	verbose bool
)

// Detected paths (set in PersistentPreRunE)
var (
	projectRoot string // The detected project root (or empty if not in a project)
	originalDir string // The directory weg was invoked from
)

// Help group IDs for the root command
const (
	groupGettingStarted = "getting-started"
	groupDailyDev       = "daily-dev"
	groupSiteData       = "site-data"
	groupApps           = "apps"
	groupDeployment     = "deployment"
	groupWegItself      = "weg-itself"
)

// rootCmd represents the base command when called without any subcommands
var rootCmd = &cobra.Command{
	Use:          "weg",
	Short:        "Manage Frappe Deployments",
	SilenceUsage: true,
	Long: `Weg is a modern CLI for managing Frappe development environments.

It provides fast, declarative configuration for Frappe apps and benches,
with support for multiple Frappe versions and databases.

Quick start:
  weg new myapp          Create a new Frappe app
  weg init               Initialize weg in existing project
  weg start              Start development servers
  weg sync               Apply configuration changes

Learn more at https://github.com/gavindsouza/weg`,
	Version: build.Version,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		// Configure output package first
		if err := configureOutput(); err != nil {
			return err
		}

		// Store original directory
		var err error
		originalDir, err = os.Getwd()
		if err != nil {
			originalDir = "."
		}

		// Handle explicit --chdir flag first
		if chdir != "" {
			if err := os.Chdir(chdir); err != nil {
				return fmt.Errorf("failed to change directory to %s: %w", chdir, err)
			}
		}

		// Find project root by walking up (without changing process CWD)
		cwd, _ := os.Getwd()
		if root, found := internalconfig.FindBenchRoot(cwd); found {
			projectRoot = root
		}

		return nil
	},
}

// mountOnce guards the commands Root attaches, since the root is a package
// value and every caller gets the same one.
var mountOnce sync.Once

// Root returns the legacy root command for the internal/cli bridge, with
// the commands built from f attached on the first call.
//
// The new remote group is mounted here, not in internal/cli: legacy code
// may import strict code, but internal/cli may not gain a path to the push,
// pull and credentials packages that the remote commands reach.
func Root(f *cmdutil.Factory) *cobra.Command {
	mountOnce.Do(func() {
		r := cliremote.NewCmdRemote(f)
		r.GroupID = groupDeployment
		rootCmd.AddCommand(r)

		c := clishell.NewCmdCall(f, nil)
		c.GroupID = groupSiteData
		rootCmd.AddCommand(c)

		d := clidoc.NewCmdDoc(f)
		d.GroupID = groupSiteData
		rootCmd.AddCommand(d)

		db := clidb.NewCmdDB(f)
		db.GroupID = groupSiteData
		rootCmd.AddCommand(db)

		b := clishell.NewCmdBench(f, nil)
		b.GroupID = groupDeployment
		rootCmd.AddCommand(b)

		py := clishell.NewCmdPy(f, nil)
		py.GroupID = groupSiteData
		rootCmd.AddCommand(py)

		ex := clishell.NewCmdExec(f, nil)
		ex.GroupID = groupSiteData
		rootCmd.AddCommand(ex)

		n := cliproject.NewCmdNew(f, nil)
		n.GroupID = groupGettingStarted
		rootCmd.AddCommand(n)

		in := cliproject.NewCmdInit(f, nil)
		in.GroupID = groupGettingStarted
		rootCmd.AddCommand(in)

		st := clisite.NewCmdSite(f)
		st.GroupID = groupSiteData
		rootCmd.AddCommand(st)

		for _, c := range []*cobra.Command{
			clienv.NewCmdSync(f, nil),
			clienv.NewCmdDoctor(f, nil),
			cliservices.NewCmdStart(f, nil),
			cliservices.NewCmdStop(f, nil),
			cliservices.NewCmdRestart(f, nil),
			cliservices.NewCmdStatus(f, nil),
			cliservices.NewCmdLogs(f, nil),
			cliapptest.NewCmdTest(f, nil),
		} {
			c.GroupID = groupDailyDev
			rootCmd.AddCommand(c)
		}
		for _, c := range []*cobra.Command{
			cliversion.NewCmdVersion(f, nil),
			cliself.NewCmdSelf(f),
		} {
			c.GroupID = groupWegItself
			rootCmd.AddCommand(c)
		}
		for _, c := range []*cobra.Command{
			clienv.NewCmdAdd(f, nil),
			clienv.NewCmdRemove(f, nil),
		} {
			c.GroupID = groupApps
			rootCmd.AddCommand(c)
		}
	})
	return rootCmd
}

func init() {
	// Global persistent flags
	rootCmd.PersistentFlags().StringVarP(&chdir, "chdir", "C", "", "Run as if weg was started in <path>")
	rootCmd.PersistentFlags().CountVarP(&verboseCount, "verbose", "v", "Increase verbosity (-v, -vv, -vvv)")
	rootCmd.PersistentFlags().StringVar(&logLevel, "log-level", "", "Set log level: quiet, normal, verbose, debug, trace")
	rootCmd.PersistentFlags().BoolVarP(&quiet, "quiet", "q", false, "Suppress non-essential output")
	rootCmd.PersistentFlags().BoolVarP(&yes, "yes", "y", false, "Assume yes for all prompts")
	rootCmd.PersistentFlags().StringVar(&configPath, "config", "", "Path to config file (default: auto-detect)")
	rootCmd.PersistentFlags().StringVarP(&outputFormat, "output", "o", "auto", "Output format: auto, json, table, plain, quiet")
	rootCmd.PersistentFlags().StringVar(&debugCategories, "debug-categories", "", "Filter debug output: all,config,state,net,git,fs,exec")

	// Mark quiet and log-level as mutually exclusive with each other
	// (verbose count is handled differently)

	// Group commands in the root help output
	rootCmd.AddGroup(
		&cobra.Group{ID: groupGettingStarted, Title: "Getting Started:"},
		&cobra.Group{ID: groupDailyDev, Title: "Daily Development:"},
		&cobra.Group{ID: groupSiteData, Title: "Site & Data:"},
		&cobra.Group{ID: groupApps, Title: "Apps:"},
		&cobra.Group{ID: groupDeployment, Title: "Deployment:"},
		&cobra.Group{ID: groupWegItself, Title: "Weg Itself:"},
	)
}

// configureOutput sets up the output package based on flags and environment.
func configureOutput() error {
	// Parse output format
	format, err := output.ParseFormat(outputFormat)
	if err != nil {
		return err
	}
	output.CurrentFormat = format

	// Determine verbosity level
	// Precedence: --log-level > -q > -v count > env var
	if logLevel != "" {
		level, err := output.ParseVerbosity(logLevel)
		if err != nil {
			return err
		}
		output.Level = level
	} else if quiet {
		output.Level = output.VerbosityQuiet
	} else if verboseCount >= 3 {
		output.Level = output.VerbosityTrace
	} else if verboseCount >= 2 {
		output.Level = output.VerbosityDebug
	} else if verboseCount >= 1 {
		output.Level = output.VerbosityVerbose
	} else {
		output.Level = output.VerbosityNormal
	}

	// Parse debug categories
	if debugCategories != "" {
		output.ParseDebugCategories(debugCategories)
	}

	// Load from environment variables (lowest precedence, won't override flags)
	output.LoadFromEnv()

	// Set backward-compatible verbose flag
	verbose = output.Level >= output.VerbosityVerbose

	// Configure prompt package
	prompt.AssumeYes = yes

	return nil
}

// IsVerbose returns true if verbose mode is enabled
func IsVerbose() bool {
	return verbose
}

// IsQuiet returns true if quiet mode is enabled
func IsQuiet() bool {
	return quiet
}

// AssumeYes returns true if --yes flag was passed
func AssumeYes() bool {
	return yes
}

// GetConfigPath returns the custom config path if set
func GetConfigPath() string {
	return configPath
}

// PrintVerbose prints a message only in verbose mode.
// Delegates to output.Verbosef for consistent output handling.
func PrintVerbose(format string, args ...any) {
	output.Verbosef(format, args...)
}

// PrintInfo prints a message unless quiet mode is enabled.
// Delegates to output.Printf for consistent output handling.
func PrintInfo(format string, args ...any) {
	output.Printf(format, args...)
}

// PrintError prints an error message to stderr (always shown).
// Delegates to output.Errorf for consistent output handling.
func PrintError(format string, args ...any) {
	output.Errorf(format, args...)
}

// GetProjectRoot returns the detected project root (may be empty if not in a project)
func GetProjectRoot() string {
	return projectRoot
}

// GetOriginalDir returns the directory weg was invoked from
func GetOriginalDir() string {
	return originalDir
}
