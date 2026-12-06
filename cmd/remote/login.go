/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package remote

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/gavindsouza/weg/internal/creds"
	wegerrors "github.com/gavindsouza/weg/internal/errors"
	"github.com/gavindsouza/weg/internal/output"
	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/spf13/cobra"
)

var (
	loginAPIKey    string
	loginAPISecret string
)

var loginCmd = &cobra.Command{
	Use:   "login <url>",
	Short: "Save credentials for a remote site",
	Long: `Save API credentials for a remote Frappe site globally.

The secret goes to the system keyring when one is usable, and otherwise
to ~/.config/weg/credentials.toml, which is created readable only by you
(0600). The credentials file records which store holds each site, and the
saved credentials are used automatically when cloning or syncing with this
site. Set WEG_CREDENTIALS_STORE to "file" or "keyring" to choose the store.

Examples:
  weg remote login https://mysite.frappe.cloud
  weg remote login https://mysite.frappe.cloud --api-key=KEY --api-secret=SECRET`,
	Args: cobra.ExactArgs(1),
	RunE: runLogin,
}

func init() {
	loginCmd.Flags().StringVar(&loginAPIKey, "api-key", "", "API key")
	loginCmd.Flags().StringVar(&loginAPISecret, "api-secret", "", "API secret")
}

func runLogin(cobraCmd *cobra.Command, args []string) error {
	siteURL := args[0]

	// Parse URL
	parsedURL, err := url.Parse(siteURL)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}

	// Ensure scheme is set; use http for localhost
	isLocalhost := strings.Contains(parsedURL.Hostname(), "localhost") ||
		parsedURL.Hostname() == "127.0.0.1" ||
		strings.HasSuffix(parsedURL.Hostname(), ".local")

	if parsedURL.Scheme == "" {
		if isLocalhost {
			parsedURL.Scheme = "http"
		} else {
			parsedURL.Scheme = "https"
		}
		siteURL = parsedURL.String()
	}

	siteHost := parsedURL.Hostname()

	// Get credentials
	apiKey := loginAPIKey
	apiSecret := loginAPISecret

	// Try environment variables
	if apiKey == "" {
		apiKey = os.Getenv("WEG_API_KEY")
	}
	if apiSecret == "" {
		apiSecret = os.Getenv("WEG_API_SECRET")
	}

	// Interactive prompt if needed
	if apiKey == "" || apiSecret == "" {
		output.Printf("Enter API credentials for %v", siteHost)
		output.Print("")
		output.Print("To create API credentials on your Frappe site:")
		output.Print("  1. Go to User Settings > API Access")
		output.Print("  2. Generate a new API Key + Secret")
		output.Print("")

		reader := bufio.NewReader(os.Stdin)

		if apiKey == "" {
			fmt.Print("API Key: ")
			apiKey, _ = reader.ReadString('\n')
			apiKey = strings.TrimSpace(apiKey)
		}

		if apiSecret == "" {
			fmt.Print("API Secret: ")
			apiSecret, _ = reader.ReadString('\n')
			apiSecret = strings.TrimSpace(apiSecret)
		}
	}

	if apiKey == "" || apiSecret == "" {
		return wegerrors.Validation("credentials", "API key and secret are required")
	}

	// Test connection
	output.Infof("Testing connection to %s...\n", siteURL)
	client := remote.NewClient(siteURL, apiKey, apiSecret)
	if err := client.Ping(cobraCmd.Context()); err != nil {
		return fmt.Errorf("failed to connect: %w", err)
	}
	output.Print("Connected")

	// Save credentials
	saved, err := creds.Default(output.Warning).Save(cobraCmd.Context(), siteHost, apiKey, creds.Secret(apiSecret))
	if err != nil {
		return wegerrors.Config("credentials", "write", err)
	}

	output.Print(saved.String())
	output.Print("")
	output.Print("You can now clone this site without entering credentials:")
	output.Printf("  weg remote clone %s", siteURL)

	return nil
}
