package site

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
)

// NewOptions holds what new runs with.
type NewOptions struct {
	common
	Name    string
	Apps    []string
	Default bool
}

// NewCmdNew returns the site new command. runF replaces the run, for
// tests of the flags.
func NewCmdNew(f *cmdutil.Factory, runF func(*NewOptions) error) *cobra.Command {
	opts := &NewOptions{common: newCommon(f)}
	cmd := &cobra.Command{
		Use:   "new <name>",
		Short: "Create a site",
		Long: `Create a site: list it in weg.toml, create it with Frappe and install its apps.

The site stays listed in weg.toml when a step fails, so running the command
again, or weg sync, resumes it. Progress goes to stderr; nothing goes to
stdout.

Examples:
  weg site new shop.localhost
  weg site new shop.localhost --apps erpnext --default`,
		Args: cmdutil.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			if runF != nil {
				return runF(opts)
			}
			return opts.execute(cmd, false, opts.run)
		},
	}
	cmd.Flags().StringSliceVar(&opts.Apps, "apps", nil, "Apps to install on the site, comma separated")
	cmd.Flags().BoolVar(&opts.Default, "default", false, "Make it the default site")
	return cmd
}

func (o *NewOptions) run(ctx context.Context) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	cfg := wegtoml.SiteConfig{Name: o.Name, Apps: o.Apps}
	if _, err = env.CreateSite(ctx, o.Runner, b, cfg, o.applyOptions()); err != nil {
		return err
	}
	notef(o.progress(), "Created site %s\n", o.Name)
	if !o.Default {
		return nil
	}
	if b, err = env.Open(b.Dir); err != nil {
		return err
	}
	if err = env.UseSite(b, o.Name); err != nil {
		return err
	}
	notef(o.progress(), "%s is the default site\n", o.Name)
	return nil
}
