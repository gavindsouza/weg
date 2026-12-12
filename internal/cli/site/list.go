package site

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/result"
)

// ListOptions holds what list runs with.
type ListOptions struct {
	common
	Output result.Options
}

// siteList is what list prints; its JSON form is the SiteInfo list.
type siteList []env.SiteInfo

// RenderText prints the sites as a table, and nothing for no site.
func (l siteList) RenderText(w io.Writer, _ bool) error {
	if len(l) == 0 {
		return nil
	}
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "SITE\tDEFAULT\tAPPS\tNOTE")
	for _, s := range l {
		def := ""
		if s.Default {
			def = "yes"
		}
		var notes []string
		if !s.Exists {
			notes = append(notes, "not created")
		}
		if !s.InConfig {
			notes = append(notes, "kept, not in weg.toml")
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.Name, def, strings.Join(s.Apps, ","), strings.Join(notes, "; "))
	}
	if err := tw.Flush(); err != nil {
		return errs.Failure(errs.CodeFailure, "format the site list", err)
	}
	for line := range strings.Lines(buf.String()) {
		if err := writeLine(w, strings.TrimRight(line, " \n")); err != nil {
			return err
		}
	}
	return nil
}

// NewCmdList returns the site list command. runF replaces the run, for
// tests of the flags.
func NewCmdList(f *cmdutil.Factory, runF func(*ListOptions) error) *cobra.Command {
	opts := &ListOptions{common: newCommon(f)}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the sites",
		Long: `List the sites of the bench: those weg.toml lists, those weg created and
those found under sites/.

--json prints the list as JSON, one object per site with name, default,
in_config, in_state, exists and apps; --jq filters it.`,
		Args: cmdutil.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			asJSON := opts.Output.JSON || opts.Output.JQ != ""
			return opts.execute(cmd, asJSON, opts.run)
		},
	}
	cmd.Flags().BoolVar(&opts.Output.JSON, "json", false, "Print the sites as JSON")
	cmd.Flags().StringVar(&opts.Output.JQ, "jq", "", "Filter the JSON with a jq expression (implies --json)")
	return cmd
}

func (o *ListOptions) run(context.Context) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	st, err := state.Load(b.Project.Root)
	if err != nil {
		return err
	}
	sites := siteList(env.ListSites(b, st))
	if len(sites) == 0 {
		notef(o.progress(), "No sites\n")
	}
	return result.Write(o.IO, sites, o.Output)
}
