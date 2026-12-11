package target

import (
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/project"
)

// The local verbs are the helper client's own.
var _ Site = (*frappe.Client)(nil)

// openLocal resolves the bench of p and its site, and returns a helper
// client for them. Both of the helper's streams go to o.Stderr, so what
// Frappe or an app prints never mixes with the command's data.
func openLocal(o Options, p project.Project) (Site, Where, error) {
	b, p, err := frappe.ResolveBench(p.Root)
	if err != nil {
		return nil, Where{}, err
	}
	name, err := frappe.ResolveSite(p, b, o.Site, o.Getenv)
	if err != nil {
		return nil, Where{}, err
	}
	c := &frappe.Client{
		Bench: b, Site: name, User: o.User, Runner: o.Runner, CacheDir: o.CacheDir,
		Stdout: o.Stderr, Stderr: o.Stderr,
	}
	return c, Where{Bench: b.Dir, Site: name}, nil
}
