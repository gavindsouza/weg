package root

import (
	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
)

const completionLong = `Print the shell completion script for bash, zsh or fish.

weg only prints the script; it writes no file. Load it from the shell's
startup file.

bash, which needs the bash-completion package; add to ~/.bashrc:
  source <(weg completion bash)

zsh, after compinit has run; add to ~/.zshrc:
  source <(weg completion zsh)

fish; add to ~/.config/fish/config.fish:
  weg completion fish | source

Completion reads only local files: site names come from the project's
weg.toml or pyproject.toml, and nothing reaches the network or a site.

Examples:
  weg completion bash
  weg completion fish | source`

// newCmdCompletion returns the completion command, which prints cobra's
// own completion script for one shell.
func newCmdCompletion(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:       "completion <bash|zsh|fish>",
		Short:     "Print the shell completion script",
		Long:      completionLong,
		ValidArgs: []string{"bash", "zsh", "fish"},
		Args:      cmdutil.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return writeCompletion(cmd.Root(), args[0], f)
		},
	}
}

func writeCompletion(root *cobra.Command, shell string, f *cmdutil.Factory) error {
	out := f.IOStreams.Out
	var err error
	switch shell {
	case "bash":
		err = root.GenBashCompletionV2(out, true)
	case "zsh":
		err = root.GenZshCompletion(out)
	case "fish":
		err = root.GenFishCompletion(out, true)
	default:
		return errs.Usage(errs.CodeUsage, "unsupported shell "+shell+": use bash, zsh or fish")
	}
	if err != nil {
		return errs.Failure(errs.CodeFailure, "cannot print the "+shell+" completion script", err)
	}
	return nil
}

// registerSiteCompletion completes the --site flag of every command that
// has one with the site names of the project.
func registerSiteCompletion(root *cobra.Command, g *globals) {
	complete := func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return g.siteNames(), cobra.ShellCompDirectiveNoFileComp
	}
	walk(root, func(c *cobra.Command) {
		if c.LocalNonPersistentFlags().Lookup("site") == nil {
			return
		}
		// An error means a completion is already registered for the flag,
		// which keeps that one.
		_ = c.RegisterFlagCompletionFunc("site", complete)
	})
}

// siteNames lists the sites of the project at -C or the working
// directory, from its config alone. Any error lists none.
func (g *globals) siteNames() []string {
	dir := g.chdir
	if dir == "" {
		dir = "."
	}
	b, err := env.Open(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(b.Config.Sites))
	for _, s := range b.Config.Sites {
		names = append(names, s.Name)
	}
	return names
}
