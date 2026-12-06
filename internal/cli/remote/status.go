package remote

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/project"
	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/push"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/remote/sitebranch"
	"github.com/gavindsouza/weg/internal/result"
	"github.com/gavindsouza/weg/internal/run"
)

// StatusOptions holds what status runs with: the streams, the git Runner,
// the environment the credential location is read from and the output
// flags.
type StatusOptions struct {
	IO     *iostreams.IOStreams
	Runner run.Runner
	Getenv func(string) string

	Output result.Options
}

// StatusResult is the JSON shape of status: fixed key names, and every list
// present. Unpushed is null, with UnpushedError saying why, when the
// documents a push would send cannot be worked out.
type StatusResult struct {
	Site          StatusSite         `json:"site"`
	SiteBranch    StatusBranch       `json:"site_branch"`
	Ahead         int                `json:"ahead"`
	Behind        int                `json:"behind"`
	Unpushed      []push.Item        `json:"unpushed"`
	UnpushedError string             `json:"unpushed_error,omitempty"`
	Excluded      []string           `json:"excluded"`
	Dirty         []gitx.StatusEntry `json:"dirty"`
	Credentials   creds.Location     `json:"credentials"`
}

// StatusSite is what site.toml records about the site.
type StatusSite struct {
	URL           string         `json:"url"`
	Name          string         `json:"name"`
	FrappeVersion string         `json:"frappe_version"`
	ClonedAt      string         `json:"cloned_at"`
	LastSync      string         `json:"last_sync"`
	Apps          []StatusApp    `json:"apps"`
	Scope         []string       `json:"scope"`
	EntityTypes   []StatusEntity `json:"entity_types"`
}

// StatusApp is an installed app and its version.
type StatusApp struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// StatusEntity is an entity type the export can hold and whether it is
// synced.
type StatusEntity struct {
	Type    string `json:"type"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
}

// StatusBranch is the site branch: its name, whether it exists here and
// the commit it is at.
type StatusBranch struct {
	Name   string `json:"name"`
	Exists bool   `json:"exists"`
	Tip    string `json:"tip"`
}

const statusLong = `Show the export's site, site branch and unpushed changes.

Status reads only the export and git. It never contacts the site and never
reads a secret from the keyring, so it works offline and prints nothing on
stderr.

It shows the site and its Frappe version, the installed apps, the modules in
scope, the entity types and the credentials' location (never the secret); the
site branch weg/site/<name> and how many commits HEAD is ahead of it or behind
it; the documents a push would send; and the files with uncommitted changes.
Where the documents a push would send cannot be worked out (the export has no
site branch, or a team's remote copy is ahead), the reason is shown in place
of them.

--json prints one object with the keys site, site_branch, ahead, behind,
unpushed, unpushed_error (only when unpushed is null), excluded, dirty and
credentials. --jq filters it.

Examples:
  weg remote status
  weg remote status --json
  weg remote status --jq .site.url`

// NewCmdStatus returns the status command. runF replaces the status
// itself, for tests of the flags; nil runs it.
func NewCmdStatus(f *cmdutil.Factory, runF func(*StatusOptions) error) *cobra.Command {
	opts := &StatusOptions{IO: f.IOStreams, Runner: f.Runner, Getenv: f.Getenv}
	cmd := &cobra.Command{
		Use:     "status",
		Aliases: []string{"info"},
		Short:   "Show the export's site, site branch and unpushed changes",
		Long:    statusLong,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runF != nil {
				return runF(opts)
			}
			return runStatus(cmd.Context(), opts)
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&opts.Output.JSON, "json", false, "Print the status as JSON")
	fl.StringVar(&opts.Output.JQ, "jq", "", "Filter the JSON status with a jq expression (implies --json)")
	return cmd
}

func runStatus(ctx context.Context, opts *StatusOptions) error {
	res, err := loadStatus(ctx, opts)
	if err != nil {
		return err
	}
	return result.Write(opts.IO, res, opts.Output)
}

// loadStatus gathers the status of the export at or above the current
// directory.
func loadStatus(ctx context.Context, opts *StatusOptions) (*StatusResult, error) {
	found, err := project.Find(".", project.Export)
	if err != nil {
		return nil, err
	}
	dir, err := found.RelFrom(".")
	if err != nil {
		return nil, err
	}
	config, err := site.LoadSiteConfig(dir)
	if err != nil {
		return nil, errs.Failure(errs.CodeConfig, "failed to read site.toml", err)
	}
	git := gitx.New(opts.Runner)
	branch, err := sitebranch.Name(ctx, git, dir, config)
	if err != nil {
		return nil, err
	}
	res := &StatusResult{
		Site:        siteStatus(config),
		SiteBranch:  StatusBranch{Name: branch.Branch},
		Excluded:    []string{},
		Credentials: creds.ForEnv(opts.Getenv, nil).Where(site.ExtractHost(config.Site.URL), dir),
	}
	if tip, ok := git.RevParse(ctx, dir, branch.Ref); ok {
		res.SiteBranch.Exists, res.SiteBranch.Tip = true, tip
		if head := git.Head(ctx, dir); head != "" {
			if res.Ahead, res.Behind, err = git.AheadBehind(ctx, dir, tip, head); err != nil {
				return nil, err
			}
		}
	}
	if res.Dirty, err = git.StatusEntries(ctx, dir); err != nil {
		return nil, err
	}
	if res.Dirty == nil {
		res.Dirty = []gitx.StatusEntry{}
	}
	res.loadUnpushed(ctx, opts.Runner)
	return res, nil
}

// loadUnpushed fills Unpushed and Excluded from the plan of a push, or
// UnpushedError when there is none to make.
func (r *StatusResult) loadUnpushed(ctx context.Context, runner run.Runner) {
	plan, err := push.Load(ctx, push.LoadOptions{Dir: ".", Runner: runner})
	if err != nil {
		r.UnpushedError = err.Error()
		return
	}
	r.Unpushed = []push.Item{}
	for _, c := range plan.Changes {
		r.Unpushed = append(r.Unpushed, push.Item{
			Type: string(c.Type), Doctype: c.Doctype, Name: c.Name, Path: c.Path, Action: string(c.Action),
		})
	}
	if plan.Excluded != nil {
		r.Excluded = plan.Excluded
	}
}

// siteStatus is what site.toml says about the site, with every list set.
func siteStatus(c *site.SiteConfig) StatusSite {
	s := StatusSite{
		URL: c.Site.URL, Name: c.Site.Name, FrappeVersion: c.Site.Frappe.Version,
		ClonedAt: c.Site.ClonedAt.Format("2006-01-02 15:04:05"),
		LastSync: c.Sync.LastSync.Format("2006-01-02 15:04:05"),
		Apps:     []StatusApp{}, Scope: []string{}, EntityTypes: []StatusEntity{},
	}
	for name, app := range c.Site.Apps {
		s.Apps = append(s.Apps, StatusApp{Name: name, Version: app.Version})
	}
	slices.SortFunc(s.Apps, func(a, b StatusApp) int { return strings.Compare(a.Name, b.Name) })
	s.Scope = append(s.Scope, c.Scope.Modules...)
	for _, def := range site.Entities() {
		if def.Shipped {
			s.EntityTypes = append(s.EntityTypes, StatusEntity{
				Type: string(def.Type), Label: def.Label, Enabled: site.Enabled(c, def.Type),
			})
		}
	}
	return s
}

// RenderText writes the status as text.
func (r StatusResult) RenderText(w io.Writer, _ bool) error {
	var b strings.Builder
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	line("Remote site: %s", r.Site.URL)
	line("Last sync:   %s", r.Site.LastSync)
	line("Credentials: %s", r.Credentials.String())
	line("")
	if r.SiteBranch.Exists {
		line("Site branch: %s (%d ahead, %d behind)", r.SiteBranch.Name, r.Ahead, r.Behind)
	} else {
		line("Site branch: %s (not created yet)", r.SiteBranch.Name)
	}
	r.renderUnpushed(line)
	r.renderDirty(line)
	line("")
	r.Site.render(line)
	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("write the status: %w", err)
	}
	return nil
}

func (r StatusResult) renderUnpushed(line func(string, ...any)) {
	switch {
	case r.Unpushed == nil:
		line("Unpushed:    unknown: %s", r.UnpushedError)
	case len(r.Unpushed) == 0:
		line("Unpushed:    no documents")
	default:
		line("Unpushed:    %d document(s)", len(r.Unpushed))
		for _, it := range r.Unpushed {
			line("  %s %s %s", it.Action, it.Doctype, it.Name)
		}
	}
	if len(r.Excluded) > 0 {
		line("Left out:    %d file(s) outside the scope or the synced types", len(r.Excluded))
	}
}

func (r StatusResult) renderDirty(line func(string, ...any)) {
	if len(r.Dirty) == 0 {
		line("Local:       no uncommitted changes")
		return
	}
	line("Local:       %d file(s) with uncommitted changes", len(r.Dirty))
	for _, d := range r.Dirty {
		line("  %s: %s", d.State, d.Path)
	}
}

func (s StatusSite) render(line func(string, ...any)) {
	line("Site Information")
	line("  Name:     %s", s.Name)
	line("  Cloned:   %s", s.ClonedAt)
	line("  Frappe:   %s", s.FrappeVersion)
	if len(s.Apps) > 0 {
		line("  Apps:")
		for _, a := range s.Apps {
			line("    %-20s %s", a.Name, a.Version)
		}
	}
	if len(s.Scope) > 0 {
		line("  Modules in scope: %s", strings.Join(s.Scope, ", "))
	} else {
		line("  Modules in scope: all")
	}
	line("  Entity types:")
	for _, e := range s.EntityTypes {
		mark := "+"
		if !e.Enabled {
			mark = "-"
		}
		line("    %s %s", mark, e.Label)
	}
}
