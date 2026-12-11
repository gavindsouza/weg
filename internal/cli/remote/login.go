package remote

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// LoginOptions holds what a login runs with: the streams, the environment
// the credentials and their store come from, the chatter the output flags
// allow, the site URL and the flag values.
type LoginOptions struct {
	IO      *iostreams.IOStreams
	Getenv  func(string) string
	Chatter func() cmdutil.Chatter

	URL       string
	APIKey    string
	APISecret string
}

// NewCmdLogin returns the login command. runF replaces the login itself,
// for tests of the flags; nil runs the login.
func NewCmdLogin(f *cmdutil.Factory, runF func(*LoginOptions) error) *cobra.Command {
	opts := &LoginOptions{IO: f.IOStreams, Getenv: f.Getenv, Chatter: f.Chatter}
	cmd := &cobra.Command{
		Use:   "login <url>",
		Short: "Save credentials for a remote site",
		Long: `Save API credentials for a remote Frappe site globally.

The secret goes to the system keyring when one is usable, and otherwise
to ~/.config/weg/credentials.toml, which is created readable only by you
(0600). The credentials file records which store holds each site, and the
saved credentials are used automatically when cloning or syncing with this
site. Set WEG_CREDENTIALS_STORE to "file" or "keyring" to choose the store.

The key and secret come from --api-key and --api-secret, then from
WEG_API_KEY and WEG_API_SECRET, and otherwise are asked for on the
terminal. Without a terminal to ask on, login exits 3 and names the flag
to pass. The connection is tested before anything is saved.

Examples:
  weg remote login https://mysite.frappe.cloud
  weg remote login https://mysite.frappe.cloud --api-key=KEY --api-secret=SECRET`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.URL = args[0]
			if runF != nil {
				return runF(opts)
			}
			return runLogin(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.APIKey, "api-key", "", "API key")
	cmd.Flags().StringVar(&opts.APISecret, "api-secret", "", "API secret")
	return cmd
}

func runLogin(ctx context.Context, opts *LoginOptions) error {
	siteURL, host, err := loginURL(opts.URL)
	if err != nil {
		return err
	}
	sink := newStderrSink(opts.IO, opts.Chatter())
	key, secret, err := loginCredentials(opts, sink, host)
	if err != nil {
		return err
	}

	sink.note(fmt.Sprintf("Testing connection to %s...", siteURL))
	if perr := site.NewClient(siteURL, key, secret).Ping(ctx); perr != nil {
		return site.Classify("connect", perr)
	}
	sink.step("Connected")

	saved, err := creds.ForEnv(opts.Getenv, sink.warn).Save(ctx, host, key, creds.Secret(secret))
	if err != nil {
		return err
	}
	if _, werr := fmt.Fprintln(opts.IO.Out, saved.String()); werr != nil {
		return fmt.Errorf("write the result: %w", werr)
	}
	sink.step("\nYou can now clone this site without entering credentials:\n  weg remote clone " + siteURL)
	return nil
}

// loginURL settles the site URL's scheme and returns it with its host. A
// URL without a scheme gets http for a local host (localhost, 127.0.0.1 or
// a .local name) and https otherwise; a URL with a scheme keeps it.
func loginURL(raw string) (siteURL, host string, err error) {
	toParse := raw
	if !strings.Contains(raw, "://") {
		toParse = "//" + raw
	}
	u, err := url.Parse(toParse)
	if err != nil || u.Hostname() == "" {
		return "", "", errs.Usage(errs.CodeUsage, fmt.Sprintf("invalid site URL %q", raw))
	}
	host = u.Hostname()
	if u.Scheme == "" {
		u.Scheme = "https"
		if strings.Contains(host, "localhost") || host == "127.0.0.1" || strings.HasSuffix(host, ".local") {
			u.Scheme = "http"
		}
	}
	return u.String(), host, nil
}

// loginCredentials takes each half from its flag, else its environment
// variable, else asks for it. Asking needs a terminal; without one it
// refuses and names the flag that answers.
func loginCredentials(opts *LoginOptions, sink *stderrSink, host string) (key, secret string, err error) {
	key, secret = opts.APIKey, opts.APISecret
	if key == "" {
		key = opts.Getenv(creds.EnvKeyVar)
	}
	if secret == "" {
		secret = opts.Getenv(creds.EnvSecretVar)
	}
	if key != "" && secret != "" {
		return key, secret, nil
	}
	if !opts.IO.CanPrompt() {
		if key == "" {
			return "", "", noTerminal("API key", host, "api-key", creds.EnvKeyVar)
		}
		return "", "", noTerminal("API secret", host, "api-secret", creds.EnvSecretVar)
	}
	sink.step(fmt.Sprintf("Enter API credentials for %s\n\n"+
		"To create API credentials on your Frappe site:\n"+
		"  1. Go to User Settings > API Access\n"+
		"  2. Generate a new API Key + Secret\n", host))
	if key == "" {
		if key, err = opts.IO.Input("API Key:", "", "api-key"); err != nil {
			return "", "", err
		}
	}
	if secret == "" {
		if secret, err = opts.IO.Password("API Secret:", "api-secret"); err != nil {
			return "", "", err
		}
	}
	secret = strings.TrimSpace(secret)
	if key == "" || secret == "" {
		return "", "", errs.Usage(errs.CodeUsage, "an API key and an API secret are both required")
	}
	return key, secret, nil
}

// noTerminal is the refusal for a credential half that only a prompt could
// still give, when there is no terminal to ask on.
func noTerminal(what, host, flag, env string) error {
	return errs.Refused(errs.CodeNeedsConfirmation, fmt.Sprintf(
		"no %s for %s and no terminal to ask for one; pass --%s or set %s", what, host, flag, env))
}
