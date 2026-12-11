/*
Copyright © 2025 Gavin <me@gavv.in>

The site's time zone, which Frappe's naive datetimes are expressed in.
*/

package history

import (
	"context"
	"fmt"
	"time"

	// Embed the zone database so a site's zone resolves on hosts without one.
	_ "time/tzdata"
)

// SiteLocation resolves the site's time zone. Frappe stores datetimes such as
// Version.creation as naive wall-clock time in this zone. When it cannot be
// read or parsed, SiteLocation returns UTC together with an error describing
// why. The caller decides whether UTC is safe: it only shifts commit dates,
// but it also shifts a version window, so a pull must not go on with it.
func (f *Fetcher) SiteLocation(ctx context.Context) (*time.Location, error) {
	name, err := f.Client.GetSystemTimeZone(ctx)
	if err != nil {
		return time.UTC, fmt.Errorf("could not read the site time zone: %w", err)
	}
	return resolveLocation(name)
}

// frappeDefaultTimeZone is the zone Frappe itself uses when System Settings
// has none (frappe.utils.get_system_timezone).
const frappeDefaultTimeZone = "Asia/Kolkata"

// resolveLocation maps a System Settings time zone name to a location. An
// empty name means Frappe's own default; an unknown one falls back to UTC
// with an error.
func resolveLocation(name string) (*time.Location, error) {
	if name == "" {
		name = frappeDefaultTimeZone
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC, fmt.Errorf("unknown site time zone %q: %w", name, err)
	}
	return loc, nil
}
