/*
Copyright © 2025 Gavin <me@gavv.in>
*/

package pull

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	remote "github.com/gavindsouza/weg/internal/remote/site"
)

// shownModules is how many of the site's modules an unknown-module error
// names.
const shownModules = 20

// splitModules returns the module names in a comma-separated list.
func splitModules(list string) []string {
	modules := []string{}
	for m := range strings.SplitSeq(list, ",") {
		if m = strings.TrimSpace(m); m != "" && !slices.Contains(modules, m) {
			modules = append(modules, m)
		}
	}
	return modules
}

// checkScope returns an error made by fail, coded unknown_module, for the
// first module of scope the site at siteURL has no Module Def for.
func checkScope(
	ctx context.Context, client *remote.Client, siteURL string, scope []string,
	fail func(code, msg string) *errs.Error,
) error {
	if len(scope) == 0 {
		return nil
	}
	rows, err := client.GetModules(ctx)
	if err != nil {
		return remote.Classify("read the site's modules", err)
	}
	var names []string
	for _, row := range rows {
		if name, _ := row["name"].(string); name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, m := range scope {
		if slices.Contains(names, m) {
			continue
		}
		shown := strings.Join(names[:min(len(names), shownModules)], ", ")
		if more := len(names) - shownModules; more > 0 {
			shown += fmt.Sprintf(" and %d more", more)
		}
		return fail(errs.CodeUnknownModule, fmt.Sprintf("no module named %q on %s; the site has: %s", m, siteURL, shown))
	}
	return nil
}
