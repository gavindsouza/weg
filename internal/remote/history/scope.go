/*
Copyright © 2025 Gavin <me@gavv.in>

[scope] modules: the modules an export fetches and exports.
*/

package history

import (
	"context"
	"strings"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// moduleScope is the set of the path segments of [scope] modules. Nil is
// every module.
type moduleScope map[string]bool

// scope returns the export's [scope] modules.
func (f *Fetcher) scope() moduleScope { return scopeOf(f.Config) }

// scopeOf returns the [scope] modules of config.
func scopeOf(config *site.SiteConfig) moduleScope {
	if config == nil || len(config.Scope.Modules) == 0 {
		return nil
	}
	s := make(moduleScope, len(config.Scope.Modules))
	for _, m := range config.Scope.Modules {
		s[export.Segment(m)] = true
	}
	return s
}

// InScope reports whether the export file at the slash path path, relative
// to the export, lies inside config's [scope] modules: every file does
// without a scope.
func InScope(config *site.SiteConfig, path string) bool {
	return scopeOf(config).holds(path)
}

// has reports whether a record filed under module is inside the scope. The
// catch-all module "_" is inside only the empty scope.
func (s moduleScope) has(module string) bool {
	return s == nil || s[export.Segment(module)]
}

// holds reports whether the export file at path lies inside the scope: its
// first segment is a scope module's.
func (s moduleScope) holds(path string) bool {
	module, _, _ := strings.Cut(path, "/")
	return s == nil || s[module]
}

// listedInScope reports whether a document, as its type's list gave it, is
// filed inside the scope. Without a scope it is, and nothing is looked up.
func (f *Fetcher) listedInScope(ctx context.Context, def site.EntityDef, doc map[string]any) bool {
	s := f.scope()
	return s == nil || s.has(f.placeModule(ctx, def, doc))
}

// scopedBaseline returns the files of baseline inside the scope. A replay
// never reads or writes the others: their documents' Versions and
// deletions find no file to change.
func (f *Fetcher) scopedBaseline(baseline map[string][]byte) map[string][]byte {
	s := f.scope()
	if s == nil {
		return baseline
	}
	out := make(map[string][]byte, len(baseline))
	for path, data := range baseline {
		if s.holds(path) {
			out[path] = data
		}
	}
	return out
}
