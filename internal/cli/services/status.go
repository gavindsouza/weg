package services

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/env"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/project"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/run"
	svc "github.com/gavindsouza/weg/internal/services"
)

// StatusOptions holds what status runs with.
type StatusOptions struct {
	IO     *iostreams.IOStreams
	Runner run.Runner

	Output result.Options
}

// StatusResult is what status prints; its JSON form is the --json output.
// Every list is present, empty rather than null.
type StatusResult struct {
	Context     string        `json:"context"`
	Path        string        `json:"path"`
	BenchDir    string        `json:"bench_dir"`
	Frappe      string        `json:"frappe"`
	DefaultSite string        `json:"default_site"`
	Apps        []AppStatus   `json:"apps"`
	Sites       []SiteStatus  `json:"sites"`
	Services    ServiceStatus `json:"services"`
}

// AppStatus is one app of weg.toml and whether apps/<name> exists.
type AppStatus struct {
	Name    string `json:"name"`
	Branch  string `json:"branch"`
	Present bool   `json:"present"`
}

// SiteStatus is one site of weg.toml and whether it has a site_config.json.
type SiteStatus struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
	Exists  bool   `json:"exists"`
}

// ServiceStatus is what runs for the bench.
type ServiceStatus struct {
	Running   bool       `json:"running"`
	Socket    string     `json:"socket"`
	Processes []svc.Proc `json:"processes"`
}

const statusLong = `Show the bench: its Frappe version, default site, sites, apps and
services.

A site exists when sites/<name>/site_config.json does; an app is present
when apps/<name> does. When process-compose answers on the bench's socket,
the processes are its own list; otherwise they come from the groups weg
recorded at start.

Output: text by default, in the same form on a terminal or not. --json
prints one object with context, path, bench_dir, frappe, default_site,
apps, sites and services; --jq filters it.

Examples:
  weg status
  weg status --json
  weg status --jq '.services.processes[].name'`

// NewCmdStatus returns the status command. runF replaces the run, for tests
// of the flags; nil prints the status.
func NewCmdStatus(f *cmdutil.Factory, runF func(*StatusOptions) error) *cobra.Command {
	opts := &StatusOptions{IO: f.IOStreams, Runner: f.Runner}
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the bench's sites, apps and services",
		Long:  statusLong,
		Args:  cmdutil.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			asJSON := opts.Output.JSON || opts.Output.JQ != ""
			return cmdutil.JSONError(cmd, opts.IO, asJSON, runStatus(cmd.Context(), opts))
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&opts.Output.JSON, "json", false, "Print the status as JSON")
	fl.StringVar(&opts.Output.JQ, "jq", "", "Filter the JSON status with a jq expression (implies --json)")
	return cmd
}

func runStatus(ctx context.Context, o *StatusOptions) error {
	b, err := env.Open(".")
	if err != nil {
		return err
	}
	st, err := svc.StatusOf(ctx, o.Runner, svc.Bench{Root: b.Project.Root, Dir: b.Dir})
	if err != nil {
		return err
	}
	return result.Write(o.IO, benchStatus(b.Project, b.Config, st), o.Output)
}

// benchStatus builds the result from the project, its config and its
// services.
func benchStatus(p project.Project, cfg wegtoml.Config, st svc.Status) StatusResult {
	res := StatusResult{
		Context:     p.Layout.String(),
		Path:        p.Root,
		BenchDir:    p.BenchDir,
		Frappe:      cfg.Frappe.Version,
		DefaultSite: defaultSite(cfg.Sites),
		Apps:        []AppStatus{},
		Sites:       []SiteStatus{},
		Services:    ServiceStatus{Running: st.Running, Socket: st.Socket, Processes: []svc.Proc{}},
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Apps)) {
		res.Apps = append(res.Apps, AppStatus{
			Name: name, Branch: cfg.Apps[name].Branch, Present: isDir(filepath.Join(p.BenchDir, "apps", name)),
		})
	}
	for _, s := range cfg.Sites {
		config := filepath.Join(p.BenchDir, "sites", s.Name, "site_config.json")
		res.Sites = append(res.Sites, SiteStatus{Name: s.Name, Default: s.Name == res.DefaultSite, Exists: isFile(config)})
	}
	res.Services.Processes = append(res.Services.Processes, st.Processes...)
	return res
}

// defaultSite is the site with default = true, else the only site, else
// none.
func defaultSite(sites []wegtoml.SiteConfig) string {
	for _, s := range sites {
		if s.DefaultSite {
			return s.Name
		}
	}
	if len(sites) == 1 {
		return sites[0].Name
	}
	return ""
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// RenderText prints the bench, its sites, apps and services.
func (r StatusResult) RenderText(w io.Writer, _ bool) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	lines := []string{
		"Bench:\t" + r.BenchDir,
		"Frappe:\t" + orNone(r.Frappe),
		"Default site:\t" + orNone(r.DefaultSite),
		"",
		"Sites:",
	}
	for _, s := range r.Sites {
		lines = append(lines, "  "+s.Name+"\t"+tags(tag{s.Default, "default"}, tag{!s.Exists, "missing"}))
	}
	lines = append(lines, "", "Apps:")
	for _, a := range r.Apps {
		lines = append(lines, "  "+a.Name+"\t"+orNone(a.Branch)+"\t"+tags(tag{!a.Present, "missing"}))
	}
	lines = append(lines, "", "Services:\t"+r.Services.describe())
	for _, p := range r.Services.Processes {
		lines = append(lines, fmt.Sprintf("  %s\t%s\tpid %d", p.Name, p.Status, p.Pid))
	}
	for _, l := range lines {
		if _, err := fmt.Fprintln(tw, l); err != nil {
			return errs.Failure(errs.CodeFailure, "write the status", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return errs.Failure(errs.CodeFailure, "write the status", err)
	}
	return nil
}

func (s ServiceStatus) describe() string {
	if s.Running {
		return "running on " + s.Socket
	}
	n := 0
	for _, p := range s.Processes {
		if p.Status == svc.StateOrphaned {
			n++
		}
	}
	if n > 0 {
		return fmt.Sprintf("not running; %d processes of a stopped daemon still run; weg stop ends them", n)
	}
	return "not running"
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// tag is a word shown when on is set.
type tag struct {
	on   bool
	word string
}

// tags joins the words of the tags that are on.
func tags(ts ...tag) string {
	var words []string
	for _, t := range ts {
		if t.on {
			words = append(words, t.word)
		}
	}
	return strings.Join(words, ", ")
}
