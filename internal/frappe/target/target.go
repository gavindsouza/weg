// Package target picks the site a shell-access command acts on and serves
// the document verbs on it, whether it is a local bench reached through
// the helper or a remote site reached over REST.
//
// The order is the one the shell-access commands promise: --url, else the
// export the working directory is in, else the local bench and its site.
// A remote site is reached only through internal/remote/site with the
// credential internal/creds resolves (docs/adr/0009); the helper never
// runs against one.
package target

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/project"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

// Site is the document verbs a command can run on either kind of site.
// Each method behaves as the *frappe.Client method of the same name.
type Site interface {
	Get(ctx context.Context, doctype, name string) (map[string]any, error)
	List(ctx context.Context, doctype string, q frappe.ListQuery) ([]map[string]any, error)
	Insert(ctx context.Context, doctype string, doc map[string]any) (map[string]any, error)
	Update(ctx context.Context, doctype, name string, patch map[string]any) (map[string]any, error)
	Delete(ctx context.Context, doctype, name string) error
	Call(ctx context.Context, method string, kwargs map[string]any) (any, error)
}

// Options are what Open needs from the command line and the process.
type Options struct {
	// Start is the directory the project search begins at; empty is the
	// working directory.
	Start string
	// URL is --url: a remote site to use instead of any project.
	URL string
	// APIKey and APISecret are --api-key and --api-secret for a remote
	// site; empty halves come from the environment, then the store.
	APIKey    string
	APISecret string
	// Site and User are --site and --user, which only a local bench takes.
	Site string
	User string
	// Getenv reads the environment; nil is the process's own.
	Getenv func(string) string
	// Runner and CacheDir are handed to the local helper.
	Runner   run.Runner
	CacheDir string
	// Stdout is the command's data stream. No verb writes to it: what the
	// helper, Frappe or an app prints while a verb runs goes to Stderr.
	Stdout io.Writer
	Stderr io.Writer
	// Warn receives a one-line notice from the credential store, such as
	// a fallback from the keyring to the file.
	Warn func(string)
}

// Where says which site Open chose, for the note a command prints to
// stderr when the target is not local.
type Where struct {
	Remote bool
	// URL is the remote site's base URL.
	URL string
	// FromExport is set when the URL came from the export's
	// .weg/site.toml rather than --url.
	FromExport bool
	// Bench and Site are the local bench's root and the site on it.
	Bench string
	Site  string
}

// String describes the target, as in "https://x (from --url)".
func (w Where) String() string {
	switch {
	case w.Remote && w.FromExport:
		return w.URL + " (the export's site)"
	case w.Remote:
		return w.URL + " (from --url)"
	default:
		return w.Site + " (bench " + w.Bench + ")"
	}
}

// Open resolves the target and returns the verbs for it. A remote target
// needs a credential; a local one is only resolved here, and no process
// runs until a verb is called.
func Open(ctx context.Context, o Options) (Site, Where, error) {
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.URL != "" {
		u, err := siteURL(o.URL)
		if err != nil {
			return nil, Where{}, err
		}
		w := Where{Remote: true, URL: u}
		s, err := openRemote(ctx, o, w, "")
		return s, w, err
	}
	p, err := project.Find(o.Start, project.Bench, project.App, project.Export)
	if err != nil {
		return nil, Where{}, err
	}
	if p.Layout == project.Export {
		w, err := exportWhere(p)
		if err != nil {
			return nil, Where{}, err
		}
		s, err := openRemote(ctx, o, w, p.Root)
		return s, w, err
	}
	return openLocal(o, p)
}

// exportWhere reads the site URL of the export rooted at p.
func exportWhere(p project.Project) (Where, error) {
	cfg, err := site.LoadSiteConfig(p.Root)
	if err != nil {
		return Where{}, err
	}
	u, err := siteURL(cfg.Site.URL)
	if err != nil {
		return Where{}, errs.Failure(errs.CodeConfig, p.Config+" has no usable site URL", err)
	}
	return Where{Remote: true, URL: u, FromExport: true}, nil
}

// siteURL settles a site URL's scheme as weg remote login does: none gives
// http for a local host (localhost, 127.0.0.1 or a .local name) and https
// otherwise. A scheme other than http or https, or no host, is a usage
// error. The result has no trailing slash.
func siteURL(raw string) (string, error) {
	toParse := raw
	if !strings.Contains(raw, "://") {
		toParse = "//" + raw
	}
	u, err := url.Parse(toParse)
	if err != nil || u.Hostname() == "" {
		return "", errs.Usage(errs.CodeUsage, fmt.Sprintf("invalid site URL %q", raw))
	}
	switch u.Scheme {
	case "":
		host := u.Hostname()
		u.Scheme = "https"
		if strings.Contains(host, "localhost") || host == "127.0.0.1" || strings.HasSuffix(host, ".local") {
			u.Scheme = "http"
		}
	case "http", "https":
	default:
		return "", errs.Usage(errs.CodeUsage, fmt.Sprintf("site URL %q must use http or https", raw))
	}
	return strings.TrimRight(u.String(), "/"), nil
}
