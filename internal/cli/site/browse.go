package site

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/frappe"
	svc "github.com/gavindsouza/weg/internal/services"
)

// BrowseOptions holds what browse runs with.
type BrowseOptions struct {
	common
	Site string
}

// NewCmdBrowse returns the site browse command. runF replaces the run,
// for tests of the arguments.
func NewCmdBrowse(f *cmdutil.Factory, runF func(*BrowseOptions) error) *cobra.Command {
	opts := &BrowseOptions{common: newCommon(f)}
	return &cobra.Command{
		Use:   "browse [<site>]",
		Short: "Print the address of a site",
		Long: `Print the address the bench serves a site on, http://<site>:<web port>. It
opens nothing; pass the address to a browser.`,
		Args: cmdutil.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				opts.Site = args[0]
			}
			if runF != nil {
				return runF(opts)
			}
			return opts.execute(cmd, false, opts.run)
		},
	}
}

func (o *BrowseOptions) run(context.Context) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	site, err := frappe.ResolveSite(b.Project, b.Frappe, o.Site, o.Getenv)
	if err != nil {
		return err
	}
	web, _ := svc.Ports(b.Config)
	return writeLine(o.IO.Out, fmt.Sprintf("http://%s:%d", site, web))
}
