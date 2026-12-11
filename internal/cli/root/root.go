// Package root builds weg's root command: the global flags, the help
// groups, every command group mounted from its NewCmdX constructor, shell
// completion, and the rules that turn every command-line mistake into a
// usage error that exits 2.
package root

import (
	"os"

	"github.com/spf13/cobra"

	cliapptest "github.com/gavindsouza/weg/internal/cli/apptest"
	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	clidb "github.com/gavindsouza/weg/internal/cli/db"
	clidoc "github.com/gavindsouza/weg/internal/cli/doc"
	clienv "github.com/gavindsouza/weg/internal/cli/env"
	cliproject "github.com/gavindsouza/weg/internal/cli/project"
	cliremote "github.com/gavindsouza/weg/internal/cli/remote"
	cliself "github.com/gavindsouza/weg/internal/cli/self"
	cliservices "github.com/gavindsouza/weg/internal/cli/services"
	clishell "github.com/gavindsouza/weg/internal/cli/shell"
	clisite "github.com/gavindsouza/weg/internal/cli/site"
	cliversion "github.com/gavindsouza/weg/internal/cli/version"
	"github.com/gavindsouza/weg/internal/errs"
)

// Help group IDs, in the order the root help lists them.
const (
	groupStart  = "start"
	groupLocal  = "local"
	groupRemote = "remote"
	groupShell  = "shell"
	groupSelf   = "self"
)

const rootLong = `weg is git for your Frappe site, and a way to build reproducible Frappe
environments.

It keeps a remote site's customisations in a git repository, with their
history replayed from the site's own Version log, and sends your edits back
over REST with an API key. It also builds reproducible Frappe environments
from a weg.toml or pyproject.toml, through Nix and devbox.

Remote site history:
  weg remote clone https://erp.example.com catalog

Local environment:
  weg new my_app

Shell access:
  weg doc get User Administrator

Docs: https://github.com/gavindsouza/weg/tree/main/docs
`

// globals holds the values of the root's persistent flags.
type globals struct {
	chdir   string
	quiet   bool
	verbose int
}

// NewCmdRoot returns the root command with every command group built from
// f. It sets f.Chatter first, because each command copies it when it is
// constructed and calls it when it runs.
func NewCmdRoot(f *cmdutil.Factory) *cobra.Command {
	g := &globals{}
	f.Chatter = func() cmdutil.Chatter { return cmdutil.Chatter{Quiet: g.quiet} }

	cmd := &cobra.Command{
		Use:           "weg",
		Short:         "Git history for Frappe sites, and reproducible Frappe environments",
		Long:          rootLong,
		Version:       f.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(c *cobra.Command, _ []string) error {
			return g.apply(c)
		},
	}
	cmd.SetVersionTemplate("weg version {{.Version}}\n")
	cmd.SetIn(f.IOStreams.In)
	cmd.SetOut(f.IOStreams.Out)
	cmd.SetErr(f.IOStreams.ErrOut)
	cmd.CompletionOptions.DisableDefaultCmd = true

	pf := cmd.PersistentFlags()
	pf.StringVarP(&g.chdir, "chdir", "C", "", "Run as if weg was started in <path>")
	pf.BoolVarP(&g.quiet, "quiet", "q", false, "Suppress non-essential output")
	pf.CountVarP(&g.verbose, "verbose", "v", "Show debug output, such as Frappe tracebacks (-vv is the same as -v)")
	_ = cmd.MarkPersistentFlagDirname("chdir")

	mount(cmd, f)
	cmd.AddCommand(withGroup(groupSelf, newCmdCompletion(f)))
	registerSiteCompletion(cmd, g)
	applyUsageRules(cmd)
	return cmd
}

// apply runs before every command c: -C changes the working directory
// before any command looks for its project, and -v turns on c's --debug,
// the only debug output weg has.
func (g *globals) apply(c *cobra.Command) error {
	if g.chdir != "" {
		if err := os.Chdir(g.chdir); err != nil {
			return errs.Usage(errs.CodeUsage, "cannot change to "+g.chdir+": "+err.Error())
		}
	}
	if g.verbose > 0 && c.Flags().Lookup("debug") != nil {
		// --debug is a bool flag, which always accepts "true".
		_ = c.Flags().Set("debug", "true")
	}
	return nil
}

// mount adds the help groups and every command group under them.
func mount(root *cobra.Command, f *cmdutil.Factory) {
	root.AddGroup(
		&cobra.Group{ID: groupStart, Title: "Start:"},
		&cobra.Group{ID: groupLocal, Title: "Local environment:"},
		&cobra.Group{ID: groupRemote, Title: "Remote sites:"},
		&cobra.Group{ID: groupShell, Title: "Shell access:"},
		&cobra.Group{ID: groupSelf, Title: "weg itself:"},
	)
	add(root, groupStart,
		cliproject.NewCmdNew(f, nil),
		cliproject.NewCmdInit(f, nil),
		clienv.NewCmdDoctor(f, nil),
	)
	add(root, groupLocal,
		clienv.NewCmdSync(f, nil),
		cliservices.NewCmdStart(f, nil),
		cliservices.NewCmdStop(f, nil),
		cliservices.NewCmdRestart(f, nil),
		cliservices.NewCmdStatus(f, nil),
		cliservices.NewCmdLogs(f, nil),
		clienv.NewCmdAdd(f, nil),
		clienv.NewCmdRemove(f, nil),
		clisite.NewCmdSite(f),
		cliapptest.NewCmdTest(f, nil),
	)
	add(root, groupRemote, cliremote.NewCmdRemote(f))
	add(root, groupShell,
		clidoc.NewCmdDoc(f),
		clishell.NewCmdCall(f, nil),
		clidb.NewCmdDB(f),
		clishell.NewCmdPy(f, nil),
		clishell.NewCmdExec(f, nil),
		clishell.NewCmdBench(f, nil),
	)
	add(root, groupSelf,
		cliversion.NewCmdVersion(f, nil),
		cliself.NewCmdSelf(f),
	)
}

// add mounts cmds under root in the help group id.
func add(root *cobra.Command, id string, cmds ...*cobra.Command) {
	for _, c := range cmds {
		root.AddCommand(withGroup(id, c))
	}
}

func withGroup(id string, c *cobra.Command) *cobra.Command {
	c.GroupID = id
	return c
}
