package site

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
)

// UseOptions holds what use runs with.
type UseOptions struct {
	common
	Name string
}

// NewCmdUse returns the site use command. runF replaces the run, for
// tests of the arguments.
func NewCmdUse(f *cmdutil.Factory, runF func(*UseOptions) error) *cobra.Command {
	opts := &UseOptions{common: newCommon(f)}
	return &cobra.Command{
		Use:   "use <name>",
		Short: "Make a site the default",
		Long: `Make a site the default in weg.toml. Commands that take an optional site act
on the default when none is named. Comments in weg.toml are kept.`,
		Args: cmdutil.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			if runF != nil {
				return runF(opts)
			}
			return opts.execute(cmd, false, opts.run)
		},
	}
}

func (o *UseOptions) run(context.Context) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	if err = env.UseSite(b, o.Name); err != nil {
		return err
	}
	notef(o.progress(), "%s is the default site\n", o.Name)
	return nil
}
