/*
Copyright © 2025 Gavin <me@gavv.in>

The site's time zone, which Frappe's naive datetimes are expressed in.
*/

package site

import (
	"context"
	"fmt"
	"strings"
)

// GetSystemTimeZone returns the site's time zone (an IANA name such as
// "Europe/Berlin") from System Settings, or "" when the site has none set.
//
// There is no fallback when System Settings cannot be read. The obvious one,
// frappe.client.get_time_zone, answers with the calling user's defaults,
// which Frappe overlays on the global ones, and User.on_update stores a
// user-level "time_zone" default whenever User.time_zone is set (on v14+ it
// is filled with the system zone, or Asia/Kolkata, at save time). So for an
// API user it returns that user's zone, not the site's, and a stale one would
// shift the version window silently.
func (c *Client) GetSystemTimeZone(ctx context.Context) (string, error) {
	msg, err := c.CallMethod(ctx, "frappe.client.get_single_value", map[string]any{
		"doctype": "System Settings",
		"field":   "time_zone",
	})
	if err != nil {
		return "", fmt.Errorf("reading System Settings (the API user needs read access on System Settings): %w", err)
	}
	tz, _ := msg.(string)
	return strings.TrimSpace(tz), nil
}
