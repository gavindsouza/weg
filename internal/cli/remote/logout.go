package remote

import (
	"context"
	"fmt"
	"net/url"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/iostreams"
)

// LogoutOptions holds what a logout runs with: the streams, the
// environment the credentials store is found from, the chatter the output
// flags allow and the site URL or host.
type LogoutOptions struct {
	IO      *iostreams.IOStreams
	Getenv  func(string) string
	Chatter func() cmdutil.Chatter

	URL string
}

// NewCmdLogout returns the logout command. runF replaces the logout
// itself, for tests of the arguments; nil runs the logout.
func NewCmdLogout(f *cmdutil.Factory, runF func(*LogoutOptions) error) *cobra.Command {
	opts := &LogoutOptions{IO: f.IOStreams, Getenv: f.Getenv, Chatter: f.Chatter}
	cmd := &cobra.Command{
		Use:   "logout <url>",
		Short: "Remove saved credentials for a remote site",
		Long: `Remove saved API credentials for a remote Frappe site.

This removes the credentials from the system keyring and from
~/.config/weg/credentials.toml, wherever they are stored. The argument is
the site's URL or its bare host name.

Examples:
  weg remote logout https://mysite.frappe.cloud`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.URL = args[0]
			if runF != nil {
				return runF(opts)
			}
			return runLogout(cmd.Context(), opts)
		},
	}
	return cmd
}

func runLogout(ctx context.Context, opts *LogoutOptions) error {
	host := logoutHost(opts.URL)
	sink := newStderrSink(opts.IO, opts.Chatter())
	removed, err := creds.ForEnv(opts.Getenv, sink.warn).Delete(ctx, host)
	if err != nil {
		return err
	}
	msg := removed.String()
	if !removed.Keyring && !removed.File {
		msg = "No saved credentials found for " + host
	}
	if _, err := fmt.Fprintln(opts.IO.Out, msg); err != nil {
		return fmt.Errorf("write the result: %w", err)
	}
	return nil
}

// logoutHost is the host of a site URL, or the argument itself when it is
// a bare host name.
func logoutHost(arg string) string {
	if u, err := url.Parse(arg); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return arg
}
