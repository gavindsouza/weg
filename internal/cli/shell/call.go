// Package shell holds the top-level shell-access commands. The group is
// not called frappe, which would clash with the internal/frappe import.
package shell

import (
	"context"
	"encoding/json"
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

// CallOptions holds what a call runs with: the streams, the Runner for the
// local helper, the environment, the chatter the output flags allow and the
// flag values.
type CallOptions struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Getenv  func(string) string
	Chatter func() cmdutil.Chatter

	Method   string
	Pairs    []string
	ArgsJSON string
	Flags    cmdutil.TargetFlags
	Output   result.Options

	// open resolves the target; nil is target.Open.
	open func(context.Context, target.Options) (target.Site, target.Where, error)
}

const callLong = `Call a whitelisted Frappe method and print what it returns.

Arguments are key=value pairs after the method name, or a JSON object given
with --args; --args - reads the object from standard input. A value that
parses as JSON is sent as JSON (n=3 is a number), any other value as a
string. Pairs win over --args.

Where it runs: with --url the call goes over the site's REST API with the
API key and secret from --api-key and --api-secret, WEG_API_KEY and
WEG_API_SECRET, or the stored credential. Inside an export it goes to the
export's site the same way. Otherwise it runs on the local bench, on the site
named by --site, WEG_SITE or the project's default, as --user.

Output: a string prints as itself, nothing prints for null, and anything else
prints as indented JSON. --json prints the value as JSON and --jq filters it.
Data goes to stdout only; notes and what the method itself prints go to
stderr.

Exit codes: 0 on success; 1 when Frappe or the site failed; 2 on a usage
error; 3 when the call was refused (a permission or a stale document);
130 when interrupted. A Frappe error shows its type and message; --debug adds
the traceback.

Examples:
  weg call frappe.ping
  weg call frappe.client.get doctype=User name=Administrator --json
  weg call myapp.api.create --args '{"customer":"CUST-001"}'
  echo '{"limit":5}' | weg call myapp.api.recent --args -
  weg call frappe.ping --url https://erp.example.com`

// NewCmdCall returns the call command. runF replaces the call itself, for
// tests of the flags; nil runs the call.
func NewCmdCall(f *cmdutil.Factory, runF func(*CallOptions) error) *cobra.Command {
	opts := &CallOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv, Chatter: f.Chatter}
	cmd := &cobra.Command{
		Use:   "call <method> [key=value...]",
		Short: "Call a whitelisted Frappe method",
		Long:  callLong,
		Args:  cmdutil.MinimumArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Method, opts.Pairs = args[0], args[1:]
			if runF != nil {
				return runF(opts)
			}
			return runCall(cmd.Context(), opts)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&opts.ArgsJSON, "args", "", "JSON object of arguments; - reads it from standard input")
	opts.Flags.AddLocal(cmd)
	opts.Flags.AddRemote(cmd)
	fl.BoolVar(&opts.Output.JSON, "json", false, "Print the result as JSON")
	fl.StringVar(&opts.Output.JQ, "jq", "", "Filter the JSON result with a jq expression (implies --json)")
	return cmd
}

func runCall(ctx context.Context, o *CallOptions) error {
	ctx, stop := cmdutil.InterruptContext(ctx)
	defer stop()
	kwargs, err := o.kwargs()
	if err != nil {
		return err
	}
	open := o.open
	if open == nil {
		open = target.Open
	}
	site, where, err := open(ctx, target.Options{
		Start: ".", URL: o.Flags.URL, APIKey: o.Flags.APIKey, APISecret: o.Flags.APISecret,
		Site: o.Flags.Site, User: o.Flags.User, Getenv: o.Getenv, Runner: o.Runner,
		Stdout: o.IO.ErrOut, Stderr: o.IO.ErrOut,
		Warn: func(msg string) { _, _ = fmt.Fprintln(o.IO.ErrOut, msg) },
	})
	if err != nil {
		return o.fail(err)
	}
	if where.Remote && !o.Chatter().Quiet {
		_, _ = fmt.Fprintln(o.IO.ErrOut, "Using "+where.String())
	}
	v, err := site.Call(ctx, o.Method, kwargs)
	if err != nil {
		return o.fail(err)
	}
	return result.Write(o.IO, value{v}, o.Output)
}

// kwargs builds the method's arguments: --args first, then the pairs on
// top.
func (o *CallOptions) kwargs() (map[string]any, error) {
	kwargs := map[string]any{}
	if o.ArgsJSON != "" {
		obj, err := cmdutil.ReadJSONObject(o.ArgsJSON, o.IO.In)
		if err != nil {
			return nil, err
		}
		kwargs = obj
	}
	pairs, err := cmdutil.ParseKeyValues(o.Pairs)
	if err != nil {
		return nil, err
	}
	for k, v := range pairs {
		kwargs[k] = v
	}
	return kwargs, nil
}

// fail returns err, after --debug printed the Python traceback it carries.
func (o *CallOptions) fail(err error) error {
	if tb := frappe.Traceback(err); tb != "" && o.Flags.Debug {
		_, _ = fmt.Fprintln(o.IO.ErrOut, tb)
	}
	return err
}

// value is a method's return value. Its JSON form is the value itself.
type value struct{ v any }

func (v value) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(v.v)
	if err != nil {
		return nil, fmt.Errorf("encode the result: %w", err)
	}
	return b, nil
}

// RenderText prints a string as itself, nothing for null and anything else
// as indented JSON.
func (v value) RenderText(w io.Writer, _ bool) error {
	var text string
	switch x := v.v.(type) {
	case nil:
		return nil
	case string:
		text = x
	default:
		b, err := json.MarshalIndent(v.v, "", "  ")
		if err != nil {
			return fmt.Errorf("encode the result: %w", err)
		}
		text = string(b)
	}
	if _, err := fmt.Fprintln(w, text); err != nil {
		return fmt.Errorf("write the result: %w", err)
	}
	return nil
}
