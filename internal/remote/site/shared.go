/*
Copyright © 2025 Gavin <me@gavv.in>

Entry points the history package uses to reach the client.
*/
package site

// These exist so the history code that moved out of this package reaches
// the client unchanged. Phase 4 folds them into the call sites.

// Request sends a raw API request; see request.
func (c *Client) Request(method, endpoint string, body any) ([]byte, error) {
	return c.request(method, endpoint, body)
}

// DeriveNameFromEmail exposes deriveNameFromEmail.
func DeriveNameFromEmail(email string) string { return deriveNameFromEmail(email) }

// getString extracts a string value from a map
func getString(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}
