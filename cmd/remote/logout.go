/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package remote

import (
	"fmt"
	"net/url"

	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/spf13/cobra"
)

var logoutCmd = &cobra.Command{
	Use:   "logout <url>",
	Short: "Remove saved credentials for a remote site",
	Long: `Remove saved API credentials for a remote Frappe site.

This removes the credentials from the system keyring and from
~/.config/weg/credentials.toml, wherever they are stored.

Examples:
  weg remote logout https://mysite.frappe.cloud`,
	Args: cobra.ExactArgs(1),
	RunE: runLogout,
}

func runLogout(cobraCmd *cobra.Command, args []string) error {
	siteURL := args[0]

	// Parse URL
	parsedURL, err := url.Parse(siteURL)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}

	siteHost := parsedURL.Hostname()
	if siteHost == "" {
		// Maybe they just passed the hostname
		siteHost = siteURL
	}

	removed, err := creds.Default(output.Warning).Delete(cobraCmd.Context(), siteHost)
	if err != nil {
		return err
	}
	if !removed.Keyring && !removed.File {
		output.Printf("No saved credentials found for %s", siteHost)
		return nil
	}
	output.Print(removed.String())
	return nil
}
