package cmd

import (
	"github.com/gavindsouza/weg/tools"
	"github.com/spf13/cobra"
)

var selfCmd = &cobra.Command{
	Use:   "self",
	Short: "Manage weg itself and its dependencies",
	Long: `Manage the weg CLI tool and its system-level dependencies.

Examples:
  weg self install-tools   # Install devbox, direnv, etc`,
}

var installCmd = &cobra.Command{
	Use:   "install-tools",
	Short: "Install required tools (devbox, direnv, etc)",
	Long: `Install system tools required by weg.

Installs devbox, direnv, and other dependencies needed to manage
Frappe environments. Safe to run multiple times — already-installed
tools are skipped.

Examples:
  weg self install-tools`,
	Run: func(cmd *cobra.Command, args []string) {
		tools.EnsureToolsInstalled()
	},
}

func init() {
	selfCmd.AddCommand(installCmd)
	rootCmd.AddCommand(selfCmd)
}
