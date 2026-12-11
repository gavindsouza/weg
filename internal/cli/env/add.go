package env

import (
	"context"
	"path"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/run"
)

// AddOptions holds what add runs with.
type AddOptions struct {
	IO      *iostreams.IOStreams
	Runner  run.Runner
	Chatter func() cmdutil.Chatter

	// App is the argument: a name, a git URL or owner/repo.
	App    string
	URL    string
	Branch string
	Path   string
	DryRun bool
}

const addLong = `Add an app to weg.toml and bring the bench up to date.

add lists the app under [apps] in weg.toml, keeping the file's comments
and every other table, then does what weg sync does: it prints the plan on
stdout and carries it out, which fetches the app and installs it. The app
is not installed on any site; weg site install-app does that.

The argument is the app's name, a git URL (the name is its last path
segment) or owner/repo on GitHub. A name needs --url or --path. --path links
a directory instead of cloning, relative to the bench.

--dry-run prints the plan and writes nothing, weg.toml included.

Examples:
  weg add erpnext --url https://github.com/frappe/erpnext --branch develop
  weg add frappe/hrms --branch develop
  weg add shop --path ../shop
  weg add frappe/payments --dry-run`

// NewCmdAdd returns the add command. runF replaces the run, for tests of
// the flags.
func NewCmdAdd(f *cmdutil.Factory, runF func(*AddOptions) error) *cobra.Command {
	opts := &AddOptions{IO: f.IOStreams, Runner: f.Runner, Chatter: f.Chatter}
	cmd := &cobra.Command{
		Use:   "add <app>",
		Short: "Add an app to weg.toml and sync it",
		Long:  addLong,
		Args:  cmdutil.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.App = args[0]
			if runF != nil {
				return runF(opts)
			}
			ctx, stop := cmdutil.InterruptContext(cmd.Context())
			defer stop()
			return cmdutil.Interrupted(ctx, runAdd(ctx, opts))
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&opts.URL, "url", "", "Git URL of the app")
	fl.StringVar(&opts.Branch, "branch", "", "Branch to check out (default: the remote's default)")
	fl.StringVar(&opts.Path, "path", "", "Link this directory instead of cloning")
	fl.BoolVar(&opts.DryRun, "dry-run", false, "Print the plan and write nothing")
	return cmd
}

func runAdd(ctx context.Context, o *AddOptions) error {
	name, app, err := appSpec(o)
	if err != nil {
		return err
	}
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	if o.DryRun {
		b, err = env.PreviewApp(b, name, app)
	} else {
		b, err = env.AddApp(b, name, app)
	}
	if err != nil {
		return err
	}
	if !o.DryRun {
		notef(progress(o.IO, o.Chatter), "Added %s to weg.toml\n", name)
	}
	return Reconcile(ctx, &SyncOptions{
		IO: o.IO, Runner: o.Runner, Chatter: o.Chatter, DryRun: o.DryRun, Output: result.Options{},
	}, b)
}

// appSpec turns the arguments into the app's name and its [apps] table.
func appSpec(o *AddOptions) (string, wegtoml.AppSettings, error) {
	name, url := o.App, o.URL
	switch {
	case strings.Contains(name, "://") || strings.HasPrefix(name, "git@"):
		if url != "" {
			return "", wegtoml.AppSettings{}, errs.Usage(errs.CodeUsage, "give the URL as the argument or as --url, not both")
		}
		name, url = repoName(name), name
	case strings.Count(name, "/") == 1 && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "/"):
		if url != "" {
			return "", wegtoml.AppSettings{}, errs.Usage(errs.CodeUsage,
				"give the repository as the argument or as --url, not both")
		}
		name, url = repoName(name), "https://github.com/"+name
	}
	if o.Path != "" && url != "" {
		return "", wegtoml.AppSettings{}, errs.Usage(errs.CodeUsage, "--path and a URL exclude each other")
	}
	if o.Path == "" && url == "" {
		return "", wegtoml.AppSettings{}, errs.Usage(errs.CodeUsage,
			"app "+name+" needs a source: pass --url, --path, or a git URL or owner/repo as the argument")
	}
	return name, wegtoml.AppSettings{URL: url, Branch: o.Branch, Path: o.Path}, nil
}

// repoName returns the last path segment of a repository location without
// its .git suffix.
func repoName(spec string) string {
	spec = strings.TrimSuffix(strings.TrimRight(spec, "/"), ".git")
	if i := strings.LastIndex(spec, ":"); i >= 0 && !strings.Contains(spec, "://") {
		spec = spec[i+1:]
	}
	return path.Base(spec)
}
