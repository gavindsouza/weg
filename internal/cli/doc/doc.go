// Package doc holds the doc command group: read and change documents on a
// local bench or a remote site.
package doc

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/frappe/target"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/run"
)

const docLong = `Read, create, change and delete documents on a Frappe site.

Where it runs: with --url the command goes over the site's REST API with the
API key and secret from --api-key and --api-secret, WEG_API_KEY and
WEG_API_SECRET, or the stored credential. Inside an export it goes to the
export's site the same way. Otherwise it runs on the local bench, on the site
named by --site, WEG_SITE or the project's default, as --user.

Output: data goes to stdout only; notes and what Frappe or an app prints go to
stderr. --json prints the result as JSON and --jq filters it.

Exit codes: 0 on success; 1 when Frappe or the site failed; 2 on a usage
error; 3 when the request was refused; 130 when interrupted.

Examples:
  weg doc get User Administrator
  weg doc list ToDo --filters '{"status":"Open"}' --fields name,description
  weg doc new ToDo description="Write the docs"
  weg doc set ToDo x status=Closed
  weg doc delete ToDo x --allow-delete
  weg doc get ToDo x --url https://erp.example.com --json`

// NewCmdDoc returns the doc group. It has no PersistentPreRunE: cobra runs
// only the nearest one, and the root's handles -C and the output setup.
func NewCmdDoc(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "doc <command>",
		Short: "Read, create, change and delete documents",
		Long:  docLong,
		Args:  cmdutil.NoArgs,
	}
	cmd.AddCommand(NewCmdGet(f, nil), NewCmdList(f, nil), NewCmdNew(f, nil), NewCmdSet(f, nil), NewCmdDelete(f, nil))
	return cmd
}

// common is what every doc command runs with: the streams, the Runner for
// the local helper, the environment, the chatter the output flags allow
// and the flags that pick the site and the output.
type common struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Getenv  func(string) string
	Chatter func() cmdutil.Chatter

	Flags  cmdutil.TargetFlags
	Output result.Options

	// open resolves the target; nil is target.Open.
	open func(context.Context, target.Options) (target.Site, target.Where, error)
}

func newCommon(f *cmdutil.Factory) common {
	return common{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv, Chatter: f.Chatter}
}

func (c *common) addFlags(cmd *cobra.Command) {
	c.Flags.AddLocal(cmd)
	c.Flags.AddRemote(cmd)
	fl := cmd.Flags()
	fl.BoolVar(&c.Output.JSON, "json", false, "Print the result as JSON")
	fl.StringVar(&c.Output.JQ, "jq", "", "Filter the JSON result with a jq expression (implies --json)")
}

// run opens the target, says on stderr which remote site it uses, runs verb
// and, with --debug, prints the traceback of its error.
func (c *common) run(ctx context.Context, verb func(context.Context, target.Site) error) error {
	return c.runAt(ctx, func(ctx context.Context, s target.Site, _ target.Where) error { return verb(ctx, s) })
}

// runAt is run for a verb that also wants to know where it runs.
func (c *common) runAt(ctx context.Context, verb func(context.Context, target.Site, target.Where) error) error {
	ctx, stop := cmdutil.InterruptContext(ctx)
	defer stop()
	open := c.open
	if open == nil {
		open = target.Open
	}
	site, where, err := open(ctx, target.Options{
		Start: ".", URL: c.Flags.URL, APIKey: c.Flags.APIKey, APISecret: c.Flags.APISecret,
		Site: c.Flags.Site, User: c.Flags.User, Getenv: c.Getenv, Runner: c.Runner,
		Stdout: c.IO.ErrOut, Stderr: c.IO.ErrOut,
		Warn: func(msg string) { _, _ = fmt.Fprintln(c.IO.ErrOut, msg) },
	})
	if err != nil {
		return c.fail(err)
	}
	if where.Remote && !c.Chatter().Quiet {
		_, _ = fmt.Fprintln(c.IO.ErrOut, "Using "+where.String())
	}
	return c.fail(verb(ctx, site, where))
}

// fail returns err, after --debug printed the Python traceback it carries.
func (c *common) fail(err error) error {
	if err == nil {
		return nil
	}
	if tb := frappe.Traceback(err); tb != "" && c.Flags.Debug {
		_, _ = fmt.Fprintln(c.IO.ErrOut, tb)
	}
	return err
}

func writeText(w io.Writer, s string) error {
	if _, err := io.WriteString(w, s); err != nil {
		return fmt.Errorf("write the result: %w", err)
	}
	return nil
}
