package site

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/gavindsouza/weg/internal/completion"
	"github.com/gavindsouza/weg/internal/config"
	wegerrors "github.com/gavindsouza/weg/internal/errors"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/gavindsouza/weg/internal/services"
	"github.com/gavindsouza/weg/internal/state"
	"github.com/spf13/cobra"
)

var installCmd = &cobra.Command{
	Use:   "install <site-name> <app-name>",
	Short: "Install an app on a site",
	Long: `Install a Frappe app on a specific site.

The app must already be installed in the bench (use 'weg app get' first).

Examples:
  weg site install mysite.localhost erpnext`,
	Args:              cobra.ExactArgs(2),
	RunE:              runInstall,
	ValidArgsFunction: completeSiteInstallArgs,
}

// completeSiteInstallArgs provides completion for site install command.
// First arg: site name, Second arg: app name
func completeSiteInstallArgs(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	switch len(args) {
	case 0:
		return completion.CompleteSiteNames(cmd, args, toComplete)
	case 1:
		return completion.CompleteAppNames(cmd, args, toComplete)
	default:
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
}

func runInstall(cmd *cobra.Command, args []string) error {
	path := "."
	absPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("invalid path: %w", err)
	}

	result, err := config.DetectProjectContext(absPath)
	if err != nil {
		return fmt.Errorf("failed to detect context: %w", err)
	}

	siteName := args[0]
	appName := args[1]

	var benchPath string
	switch result.Context {
	case config.ContextWegBench:
		benchPath = result.BenchPath
	case config.ContextWegApp:
		benchPath = result.BenchPath
	default:
		return wegerrors.NotInProject(absPath)
	}

	sitesDir := filepath.Join(benchPath, "sites")
	sitePath := filepath.Join(sitesDir, siteName)
	appsDir := filepath.Join(benchPath, "apps")
	appPath := filepath.Join(appsDir, appName)

	// Check if site exists
	if _, err := os.Stat(sitePath); os.IsNotExist(err) {
		return wegerrors.NotFound("site", siteName)
	}

	// Check if app is installed
	if _, err := os.Stat(appPath); os.IsNotExist(err) {
		return wegerrors.NotFound("app", appName)
	}

	output.Infof("Installing %s on %s...", appName, siteName)

	if _, err := services.StartDatabase(benchPath); err != nil {
		return err
	}
	benchCmd, err := frappe.BenchCommand("", benchPath, []string{"frappe", "--site", siteName, "install-app", appName})
	if err != nil {
		return err
	}
	benchCmd.Stdout = os.Stdout
	benchCmd.Stderr = os.Stderr

	if err := runInterruptible(benchCmd); err != nil {
		return fmt.Errorf("failed to install app: %w", err)
	}

	// Update state
	st, err := state.Load(absPath)
	if err != nil {
		st = state.NewState()
	}

	if siteState, ok := st.Sites[siteName]; ok {
		// Check if app already in list
		hasApp := false
		for _, a := range siteState.Apps {
			if a == appName {
				hasApp = true
				break
			}
		}
		if !hasApp {
			siteState.Apps = append(siteState.Apps, appName)
			st.Sites[siteName] = siteState
		}
	} else {
		st.AddSite(state.SiteState{
			Name: siteName,
			Apps: []string{appName},
		})
	}

	if err := st.Save(absPath); err != nil {
		output.Warningf("Failed to save state: %v", err)
	}

	output.Successf("Successfully installed %s on %s", appName, siteName)
	return nil
}
