package cmdutil

import "github.com/spf13/cobra"

// TargetFlags are the flags that pick the site a shell-access command acts
// on.
type TargetFlags struct {
	Site      string
	URL       string
	APIKey    string
	APISecret string
	User      string
	// Debug shows Frappe tracebacks.
	Debug bool
}

// AddLocal adds the flags a local bench takes.
func (t *TargetFlags) AddLocal(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&t.Site, "site", "", "Site of the local bench (default: WEG_SITE, then the project's default site)")
	// The default is empty, not "Administrator", so a remote target can
	// tell a --user the person gave from the default; an empty user acts
	// as Administrator on a local bench.
	fl.StringVar(&t.User, "user", "", "Frappe user to act as on a local bench (default Administrator)")
	fl.BoolVar(&t.Debug, "debug", false, "Show Frappe tracebacks")
}

// AddRemote adds the flags a remote site takes.
func (t *TargetFlags) AddRemote(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&t.URL, "url", "", "Act on this remote site over its REST API instead of a local bench")
	fl.StringVar(&t.APIKey, "api-key", "", "API key for the remote site (default: WEG_API_KEY, then stored)")
	fl.StringVar(&t.APISecret, "api-secret", "", "API secret for the remote site (default: WEG_API_SECRET, then stored)")
}
