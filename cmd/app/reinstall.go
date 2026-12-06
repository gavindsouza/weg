package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/gavindsouza/weg/internal/completion"
	"github.com/gavindsouza/weg/internal/config"
	wegerrors "github.com/gavindsouza/weg/internal/errors"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/gavindsouza/weg/internal/prompt"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/state"
	"github.com/spf13/cobra"
)

var reinstallCmd = &cobra.Command{
	Use:   "reinstall <app>",
	Short: "Reinstall an app (uninstall + install)",
	Long: `Reinstall an app by uninstalling and installing it again.

This is useful during development to reset the app's data
and reload fixtures from scratch.

WARNING: This will delete all data created by the app!

Examples:
  weg app reinstall myapp
  weg app reinstall myapp --site test.localhost
  weg app reinstall myapp --force  # Skip confirmation`,
	Args:              cobra.ExactArgs(1),
	RunE:              runReinstall,
	ValidArgsFunction: completion.CompleteAppNamesForArg(0),
}

var (
	reinstallSite  string
	reinstallForce bool
)

func init() {
	AppCmd.AddCommand(reinstallCmd)
	reinstallCmd.Flags().StringVar(&reinstallSite, "site", "", "Site to reinstall app on")
	reinstallCmd.Flags().BoolVar(&reinstallForce, "force", false, "Skip confirmation")
}

func runReinstall(cmd *cobra.Command, args []string) error {
	appName := args[0]

	path := "."
	absPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("invalid path: %w", err)
	}

	result, err := config.DetectProjectContext(absPath)
	if err != nil {
		return fmt.Errorf("failed to detect context: %w", err)
	}

	var benchPath string
	switch result.Context {
	case config.ContextWegBench:
		benchPath = result.BenchPath
	case config.ContextWegApp:
		benchPath = result.BenchPath
	default:
		return wegerrors.NotInProject(absPath)
	}

	// Verify app exists
	appPath := filepath.Join(benchPath, "apps", appName)
	if _, err := os.Stat(appPath); os.IsNotExist(err) {
		return wegerrors.NotFound("app", appName)
	}

	// Determine site
	site := reinstallSite
	if site == "" {
		st, err := state.Load(absPath)
		if err == nil {
			site = st.GetDefaultSite()
		}
		if site == "" {
			currentSitePath := filepath.Join(benchPath, "sites", "currentsite.txt")
			data, _ := os.ReadFile(currentSitePath)
			site = strings.TrimSpace(string(data))
		}
	}

	if site == "" {
		return wegerrors.Usage("no site specified and no default site found")
	}

	// Confirm
	if !reinstallForce {
		output.Printf("This will reinstall %s on %s", appName, site)
		output.Warning("All data created by this app will be DELETED!")
		if !prompt.Confirm("Continue?") {
			output.Print("Cancelled")
			return nil
		}
	}

	// Frappe's own uninstall-app, install-app and clear-cache commands take
	// the site and app as arguments, so they travel as data rather than
	// inside Python source.
	output.Infof("Uninstalling %s from %s...", appName, site)

	uninstallOutput, err := frappeOutput(benchPath, "frappe", "--site", site, "uninstall-app", appName, "--yes")
	if err != nil {
		return fmt.Errorf("failed to uninstall app: %w", err)
	}

	// uninstall-app reports an app the site does not have and exits 0.
	if strings.Contains(uninstallOutput, "not installed") {
		output.Infof("App %s was not installed, proceeding with install...", appName)
	} else {
		output.Successf("Uninstalled %s", appName)
	}

	// Now, install the app
	output.Infof("Installing %s on %s...", appName, site)

	if _, err := frappeOutput(benchPath, "frappe", "--site", site, "install-app", appName); err != nil {
		return fmt.Errorf("failed to install app: %w", err)
	}

	// Clear cache after reinstall
	output.Info("Clearing cache...")

	_, _ = frappeOutput(benchPath, "frappe", "--site", site, "clear-cache") // Ignore errors

	output.Successf("Reinstalled %s on %s", appName, site)
	return nil
}

// frappeOutput runs a bench_helper command in the bench and returns its
// combined output; a failure carries the output.
func frappeOutput(benchPath string, args ...string) (string, error) {
	c, err := frappe.BenchCommand("", benchPath, args)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	c.Stdout = &out
	c.Stderr = &out
	if err := runInterruptible(c); err != nil {
		if msg := strings.TrimSpace(out.String()); msg != "" {
			return out.String(), fmt.Errorf("%w: %s", err, msg)
		}
		return out.String(), err
	}
	return out.String(), nil
}

// runInterruptible runs c. c runs in its own process group, so a Ctrl-C
// typed at the terminal reaches weg and not c: weg then stops c and exits
// with status 130, as it did when c shared its group.
func runInterruptible(c run.Cmd) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := run.Exec{}.Run(ctx, c)
	if ctx.Err() != nil {
		os.Exit(130)
	}
	return err
}
