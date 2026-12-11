/*
Copyright © 2025 Gavin <me@gavv.in>

Frappe REST API client for remote site operations.
*/

// Package site is the Frappe REST client for a remote site, with the site
// configuration and credentials of an export.
package site

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
)

// Client is a Frappe REST API client
type Client struct {
	BaseURL    string
	APIKey     string
	APISecret  string
	HTTPClient *http.Client
}

// NewClient creates a new Frappe API client
func NewClient(baseURL, apiKey, apiSecret string) *Client {
	// Ensure URL doesn't have trailing slash
	baseURL = strings.TrimRight(baseURL, "/")

	return &Client{
		BaseURL:   baseURL,
		APIKey:    apiKey,
		APISecret: apiSecret,
		HTTPClient: &http.Client{
			Timeout: httpTimeout(),
		},
	}
}

// httpTimeout returns the per-request timeout. Heavy queries (e.g. paginating
// the Version table with its large `data` blobs) can exceed the old 30s default
// on big sites, which silently dropped version history from clones.
// Override with WEG_HTTP_TIMEOUT (seconds).
func httpTimeout() time.Duration {
	if v := os.Getenv("WEG_HTTP_TIMEOUT"); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	return 120 * time.Second
}

// APIResponse represents a standard Frappe API response
type APIResponse struct {
	Message any    `json:"message"`
	Exc     string `json:"exc,omitempty"`
	ExcType string `json:"exc_type,omitempty"`
}

// APIError is an error response from the Frappe API, preserving the HTTP
// status code so callers can distinguish "document not found" from real
// failures (auth, validation, server errors).
type APIError struct {
	StatusCode int
	Message    string
	// ExcType is the exception's class name: exc_type in a v1 answer,
	// errors[0].type in a v2 one.
	ExcType string
	// Messages are the messages Frappe showed the user, as plain text:
	// _server_messages in a v1 answer, errors[].message in a v2 one.
	Messages []string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("API error (%d): %s", e.StatusCode, e.Message)
}

// IsNotFound reports whether err is a Frappe API 404 (document not found).
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound
}

// IsTimestampMismatch reports whether err is Frappe refusing a write whose
// modified is not the document's current one. Frappe answers any
// validation failure with 417 too, so only the exception type tells a
// conflict apart.
func IsTimestampMismatch(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusExpectationFailed &&
		apiErr.ExcType == "TimestampMismatchError"
}

// ServerMessage returns what the site told the user about a failed request:
// its messages, else the exception type, else the HTTP status. It never
// returns the traceback. An error that is not a site answer gives its text.
func ServerMessage(err error) string {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	switch {
	case len(apiErr.Messages) > 0:
		return strings.Join(apiErr.Messages, "; ")
	case apiErr.ExcType != "":
		return apiErr.ExcType
	default:
		return fmt.Sprintf("HTTP %d", apiErr.StatusCode)
	}
}

// IsForbidden reports whether err is a Frappe API 403 (no permission).
func IsForbidden(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusForbidden
}

// DocListResponse represents a response from get_list
type DocListResponse struct {
	Data []map[string]any `json:"data"`
}

// requestAttempts is how many times a body-less request is tried when it
// times out. The wait before attempt n+1 is n seconds.
const requestAttempts = 3

// request makes an authenticated request to the Frappe API. ctx ends the
// request and any wait between retries.
func (c *Client) request(ctx context.Context, method, endpoint string, body any) ([]byte, error) {
	respBody, _, err := c.exchange(ctx, method, endpoint, body)
	return respBody, err
}

// exchange is request that also returns the response's headers.
func (c *Client) exchange(
	ctx context.Context, method, endpoint string, body any,
) (respBody []byte, header http.Header, err error) {
	req, err := c.newRequest(ctx, method, endpoint, body)
	if err != nil {
		return nil, nil, err
	}
	resp, err := c.send(ctx, req, body == nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("failed to close response: %w", cerr)
		}
	}()
	respBody, err = readResponse(resp)
	return respBody, resp.Header, err
}

// newRequest builds the request with its JSON body, headers and API key.
func (c *Client) newRequest(ctx context.Context, method, endpoint string, body any) (*http.Request, error) {
	var reqBody io.Reader
	if body != nil {
		jsonBody, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal request body: %w", err)
		}
		reqBody = bytes.NewBuffer(jsonBody)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+endpoint, reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	// ADR 0012: every write names weg as the agent. Only Frappe develop
	// records it, so nothing may depend on it.
	if method != http.MethodGet {
		req.Header.Set("X-Frappe-Agent", "weg")
	}
	if c.APIKey != "" && c.APISecret != "" {
		req.Header.Set("Authorization", fmt.Sprintf("token %s:%s", c.APIKey, c.APISecret))
	}
	return req, nil
}

// send sends req, retrying transient timeouts. A retry is only safe when
// there is no body to re-send (GETs): the body would already be drained on
// a second attempt. The wait between attempts grows linearly and ends early
// when ctx is cancelled.
func (c *Client) send(ctx context.Context, req *http.Request, retryable bool) (*http.Response, error) {
	for attempt := 1; ; attempt++ {
		resp, err := c.HTTPClient.Do(req)
		if err == nil {
			return resp, nil
		}
		if !retryable || attempt >= requestAttempts || !isTimeout(err) {
			return nil, fmt.Errorf("request failed: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("request failed: %w", errors.Join(err, ctx.Err()))
		case <-time.After(time.Duration(attempt) * time.Second):
		}
	}
}

// readResponse reads the response body, turning an error status into an
// APIError that carries Frappe's exception text when there is one.
func readResponse(resp *http.Response) ([]byte, error) {
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode >= http.StatusBadRequest {
		msg := string(respBody)
		var apiResp APIResponse
		if json.Unmarshal(respBody, &apiResp) == nil && apiResp.Exc != "" {
			msg = apiResp.Exc
		}
		excType, messages := writeError(respBody)
		return nil, &APIError{StatusCode: resp.StatusCode, Message: msg, ExcType: excType, Messages: messages}
	}

	return respBody, nil
}

// writeError reads the exception type and the user-facing messages of an
// error answer, in the v1 shape (exc_type, _server_messages) or the v2 one
// (errors[].type and .message). Each field is decoded on its own, so one
// of an unexpected shape does not hide the others.
func writeError(body []byte) (excType string, messages []string) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return "", nil
	}
	_ = json.Unmarshal(fields["exc_type"], &excType)
	messages = serverMessages(fields["_server_messages"])

	var v2 []struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if json.Unmarshal(fields["errors"], &v2) != nil {
		return excType, messages
	}
	if excType == "" && len(v2) > 0 {
		excType = v2[0].Type
	}
	if len(messages) == 0 {
		for _, e := range v2 {
			if text := plainText(e.Message); text != "" {
				messages = append(messages, text)
			}
		}
	}
	return excType, messages
}

// serverMessages decodes v1's _server_messages: a JSON string holding a
// JSON array of JSON strings, each an object with a message.
func serverMessages(raw json.RawMessage) []string {
	var outer string
	if json.Unmarshal(raw, &outer) != nil {
		return nil
	}
	var entries []string
	if json.Unmarshal([]byte(outer), &entries) != nil {
		return nil
	}
	var messages []string
	for _, entry := range entries {
		var m struct {
			Message string `json:"message"`
		}
		text := entry
		if json.Unmarshal([]byte(entry), &m) == nil {
			text = m.Message
		}
		if text = plainText(text); text != "" {
			messages = append(messages, text)
		}
	}
	return messages
}

var htmlTag = regexp.MustCompile(`<[^>]*>`)

// plainText strips the HTML Frappe puts in a message to the user.
func plainText(s string) string {
	return strings.TrimSpace(html.UnescapeString(htmlTag.ReplaceAllString(s, "")))
}

// isTimeout reports whether err is a network/client timeout (including
// http.Client.Timeout "awaiting headers"), which is worth retrying.
func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// Ping tests the connection to the Frappe site
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.request(ctx, http.MethodGet, "/api/method/frappe.ping", nil)
	return err
}

// PingHost asks the Frappe server listening on addr, a host:port, to ping
// the site named host, as a browser that resolved host to addr would:
// Frappe picks the site by the Host header, so a site name that does not
// resolve can still be pinged. Only an answer of "pong" passes. It sends
// one request and leaves retrying to the caller.
func PingHost(ctx context.Context, addr, host string) (err error) {
	c := NewClient("http://"+addr, "", "")
	req, err := c.newRequest(ctx, http.MethodGet, "/api/method/frappe.ping", nil)
	if err != nil {
		return err
	}
	req.Host = host
	resp, err := c.send(ctx, req, false)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("failed to close response: %w", cerr)
		}
	}()
	body, err := readResponse(resp)
	if err != nil {
		return err
	}
	var reply struct {
		Message string `json:"message"`
	}
	if jerr := json.Unmarshal(body, &reply); jerr != nil || reply.Message != "pong" {
		return fmt.Errorf("%s on %s answered ping with %q, not pong", host, addr, plainText(string(body)))
	}
	return nil
}

// ServerTime returns the site's clock, to the second, as the Date header of
// its answer to a ping gives it.
func (c *Client) ServerTime(ctx context.Context) (time.Time, error) {
	_, header, err := c.exchange(ctx, http.MethodGet, "/api/method/frappe.ping", nil)
	if err != nil {
		return time.Time{}, err
	}
	raw := header.Get("Date")
	if raw == "" {
		return time.Time{}, errs.Failure(errs.CodeSiteError, "the site's answer carries no Date header", nil)
	}
	t, err := http.ParseTime(raw)
	if err != nil {
		return time.Time{}, errs.Failure(errs.CodeSiteError, fmt.Sprintf("the site's Date header %q is not a date", raw), err)
	}
	return t, nil
}

// GetDoc retrieves a single document
func (c *Client) GetDoc(ctx context.Context, doctype, name string) (map[string]any, error) {
	endpoint := fmt.Sprintf("/api/resource/%s/%s", url.PathEscape(doctype), url.PathEscape(name))

	respBody, err := c.request(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}

	var result struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return result.Data, nil
}

// GetList retrieves a list of documents
func (c *Client) GetList(
	ctx context.Context, doctype string, filters map[string]any, fields []string, limit int,
) ([]map[string]any, error) {
	endpoint := fmt.Sprintf("/api/resource/%s", url.PathEscape(doctype))

	// Build query parameters
	params, err := listParams(filters, fields)
	if err != nil {
		return nil, err
	}
	if limit > 0 {
		params.Set("limit_page_length", fmt.Sprintf("%d", limit))
	}

	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}

	respBody, err := c.request(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}

	var result struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return result.Data, nil
}

// listParams returns the query parameters for a list's filters and fields,
// leaving out the empty ones.
func listParams(filters map[string]any, fields []string) (url.Values, error) {
	params := url.Values{}
	if len(filters) > 0 {
		filtersJSON, err := json.Marshal(filters)
		if err != nil {
			return nil, fmt.Errorf("encode filters: %w", err)
		}
		params.Set("filters", string(filtersJSON))
	}
	if len(fields) > 0 {
		fieldsJSON, err := json.Marshal(fields)
		if err != nil {
			return nil, fmt.Errorf("encode fields: %w", err)
		}
		params.Set("fields", string(fieldsJSON))
	}
	return params, nil
}

// listPageSize is the number of rows GetAll asks for per page.
const listPageSize = 100

// GetAll returns every document of doctype that matches filters (field to
// value, or to an ["in", values] pair), with fields, name always among
// them. It pages in name order, each page after the last name served, so a
// record saved between two pages is neither served twice nor skipped, as
// it would be with offsets into an order that moves.
func (c *Client) GetAll(
	ctx context.Context, doctype string, filters map[string]any, fields []string,
) ([]map[string]any, error) {
	if !slices.Contains(fields, "name") && !slices.Contains(fields, "*") {
		fields = append(slices.Clone(fields), "name")
	}
	base := listFilters(doctype, filters)
	var all []map[string]any
	for last := ""; ; {
		page := base
		if last != "" {
			page = append(slices.Clone(base), []any{doctype, "name", ">", last})
		}
		body, err := c.GetListPage(ctx, doctype, ListQuery{
			Filters: page, Fields: fields, OrderBy: "name asc", Length: listPageSize,
		})
		if err != nil {
			return nil, err
		}
		var result struct {
			Data []map[string]any `json:"data"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			return nil, fmt.Errorf("failed to parse response: %w", err)
		}
		all = append(all, result.Data...)
		if len(result.Data) < listPageSize {
			return all, nil
		}
		next, _ := result.Data[len(result.Data)-1]["name"].(string)
		if next == "" || next == last {
			return nil, fmt.Errorf("list %s: a full page ends without a name to continue after", doctype)
		}
		last = next
	}
}

// listFilters turns a filter map into Frappe's filter list,
// [doctype, field, operator, value], in field order. An ["in", values]
// pair keeps its operator; any other value is compared with "=".
func listFilters(doctype string, filters map[string]any) []any {
	out := []any{}
	for _, field := range slices.Sorted(maps.Keys(filters)) {
		op, value := "=", filters[field]
		if pair, ok := value.([]any); ok && len(pair) == 2 {
			if name, isOp := pair[0].(string); isOp {
				op, value = name, pair[1]
			}
		}
		out = append(out, []any{doctype, field, op, value})
	}
	return out
}

// ListQuery is one page of a resource list query.
type ListQuery struct {
	Filters any
	Fields  []string
	OrderBy string
	Start   int
	Length  int
}

// GetListPage fetches one page of doctype's list and returns the raw
// response body for the caller to decode.
func (c *Client) GetListPage(ctx context.Context, doctype string, q ListQuery) ([]byte, error) {
	filters, err := json.Marshal(q.Filters)
	if err != nil {
		return nil, fmt.Errorf("encode filters: %w", err)
	}
	fields, err := json.Marshal(q.Fields)
	if err != nil {
		return nil, fmt.Errorf("encode fields: %w", err)
	}
	params := url.Values{}
	params.Set("filters", string(filters))
	params.Set("fields", string(fields))
	params.Set("order_by", q.OrderBy)
	params.Set("limit_page_length", strconv.Itoa(q.Length))
	params.Set("limit_start", strconv.Itoa(q.Start))
	return c.request(ctx, http.MethodGet, "/api/resource/"+url.PathEscape(doctype)+"?"+params.Encode(), nil)
}

// CallMethod calls a whitelisted Frappe method
func (c *Client) CallMethod(ctx context.Context, method string, args map[string]any) (any, error) {
	endpoint := fmt.Sprintf("/api/method/%s", method)

	// Frappe requires a body for POST requests; use empty object if no args
	body := args
	if body == nil {
		body = map[string]any{}
	}

	respBody, err := c.request(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return nil, err
	}

	var result APIResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return result.Message, nil
}

// InsertDoc creates a new document
func (c *Client) InsertDoc(ctx context.Context, doctype string, doc map[string]any) (map[string]any, error) {
	endpoint := fmt.Sprintf("/api/resource/%s", url.PathEscape(doctype))

	respBody, err := c.request(ctx, http.MethodPost, endpoint, doc)
	if err != nil {
		return nil, err
	}

	var result struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return result.Data, nil
}

// UpdateDoc updates an existing document, sending modified, the value the
// update was based on, so that Frappe refuses it with a
// TimestampMismatchError when the document changed since. It refuses to
// send an update without modified: Frappe skips its check then and
// overwrites the document. doc is not changed.
func (c *Client) UpdateDoc(
	ctx context.Context, doctype, name string, doc map[string]any, modified string,
) (map[string]any, error) {
	if modified == "" {
		return nil, errs.Failure(errs.CodeMissingModified,
			fmt.Sprintf("refusing to update %s %s without the modified value it was based on", doctype, name), nil)
	}
	body := maps.Clone(doc)
	if body == nil {
		body = map[string]any{}
	}
	body["modified"] = modified

	endpoint := fmt.Sprintf("/api/resource/%s/%s", url.PathEscape(doctype), url.PathEscape(name))

	respBody, err := c.request(ctx, http.MethodPut, endpoint, body)
	if err != nil {
		return nil, err
	}

	var result struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return result.Data, nil
}

// DeleteDoc deletes a document
func (c *Client) DeleteDoc(ctx context.Context, doctype, name string) error {
	endpoint := fmt.Sprintf("/api/resource/%s/%s", url.PathEscape(doctype), url.PathEscape(name))
	_, err := c.request(ctx, http.MethodDelete, endpoint, nil)
	return err
}

// GetInstalledApps retrieves the list of installed apps
func (c *Client) GetInstalledApps(ctx context.Context) ([]map[string]any, error) {
	result, err := c.CallMethod(ctx, "frappe.client.get_list", map[string]any{
		"doctype": "Installed Application",
		"fields":  []string{"app_name", "app_version", "git_branch"},
	})
	if err != nil {
		// Fallback: try Module Def to infer apps
		return c.GetAll(ctx, "Module Def", nil, []string{"name", "app_name", "module_name"})
	}

	if apps, ok := result.([]any); ok {
		var appList []map[string]any
		for _, app := range apps {
			if appMap, ok := app.(map[string]any); ok {
				appList = append(appList, appMap)
			}
		}
		return appList, nil
	}

	return nil, fmt.Errorf("unexpected response format")
}

// GetModules retrieves all Module Def records
func (c *Client) GetModules(ctx context.Context) ([]map[string]any, error) {
	return c.GetAll(ctx, "Module Def", nil, []string{"name", "app_name", "module_name"})
}

// GetFrappeVersion retrieves the Frappe version
func (c *Client) GetFrappeVersion(ctx context.Context) (string, error) {
	result, err := c.CallMethod(ctx, "frappe.utils.change_log.get_versions", nil)
	if err != nil {
		return "", err
	}

	if versions, ok := result.(map[string]any); ok {
		if frappe, ok := versions["frappe"].(map[string]any); ok {
			if version, ok := frappe["version"].(string); ok {
				return version, nil
			}
		}
	}

	return "", fmt.Errorf("could not determine Frappe version")
}

// VersionRecord represents a single version history entry
type VersionRecord struct {
	Name       string `json:"name"`
	RefDoctype string `json:"ref_doctype"`
	Docname    string `json:"docname"`
	Owner      string `json:"owner"`
	Creation   string `json:"creation"`
	Data       string `json:"data"` // JSON string of version data

	// Synthetic marks a creation record weg derived from a document's own
	// creation/owner fields (Frappe writes no Version on insert). Never set
	// on records fetched from the site.
	Synthetic bool `json:"weg_synthetic,omitempty"`

	// Deleted marks a record built from a Deleted Document row: the
	// document was deleted at Creation by Owner. Never set on Versions.
	Deleted bool `json:"weg_deleted,omitempty"`
}

// UserInfo contains basic user information
type UserInfo struct {
	Email    string
	FullName string
}

// GetUsers retrieves user information for a list of emails/usernames
func (c *Client) GetUsers(ctx context.Context, emails []string) (map[string]UserInfo, error) {
	if len(emails) == 0 {
		return make(map[string]UserInfo), nil
	}

	// Deduplicate emails
	seen := make(map[string]bool)
	var uniqueEmails []string
	for _, email := range emails {
		if !seen[email] && email != "" {
			seen[email] = true
			uniqueEmails = append(uniqueEmails, email)
		}
	}

	// Fetch users
	filters := map[string]any{
		"name": []any{"in", uniqueEmails},
	}
	docs, err := c.GetAll(ctx, "User", filters, []string{"name", "full_name", "email"})
	if err != nil {
		return nil, err
	}

	users := make(map[string]UserInfo)
	for _, doc := range docs {
		name, _ := doc["name"].(string)
		fullName, _ := doc["full_name"].(string)
		email, _ := doc["email"].(string)

		if name != "" {
			// Use full_name if available, otherwise derive from email
			if fullName == "" {
				fullName = DeriveNameFromEmail(name)
			}
			users[name] = UserInfo{
				Email:    email,
				FullName: fullName,
			}
		}
	}

	// Add fallback for users not found
	for _, email := range uniqueEmails {
		if _, exists := users[email]; !exists {
			users[email] = UserInfo{
				Email:    email,
				FullName: DeriveNameFromEmail(email),
			}
		}
	}

	return users, nil
}

// GetDocTypeModules retrieves the module for each specified DocType
// Returns a map of doctype name -> module name
func (c *Client) GetDocTypeModules(ctx context.Context, doctypes []string) (map[string]string, error) {
	if len(doctypes) == 0 {
		return make(map[string]string), nil
	}

	// Deduplicate
	seen := make(map[string]bool)
	var uniqueDocTypes []string
	for _, dt := range doctypes {
		if !seen[dt] && dt != "" {
			seen[dt] = true
			uniqueDocTypes = append(uniqueDocTypes, dt)
		}
	}

	// Fetch DocTypes with their modules
	filters := map[string]any{
		"name": []any{"in", uniqueDocTypes},
	}
	docs, err := c.GetAll(ctx, "DocType", filters, []string{"name", "module"})
	if err != nil {
		return nil, err
	}

	result := make(map[string]string)
	for _, doc := range docs {
		name, _ := doc["name"].(string)
		module, _ := doc["module"].(string)
		if name != "" {
			if module == "" {
				module = "_"
			}
			result[name] = module
		}
	}

	return result, nil
}

// DeriveNameFromEmail extracts a readable name from an email address
func DeriveNameFromEmail(email string) string {
	// Handle special cases
	if email == "Administrator" {
		return "Administrator"
	}
	if email == "Guest" {
		return "Guest"
	}

	// Extract part before @
	parts := strings.Split(email, "@")
	if len(parts) == 0 || parts[0] == "" {
		return email
	}

	name := parts[0]
	// Replace dots and underscores with spaces and title case
	name = strings.ReplaceAll(name, ".", " ")
	name = strings.ReplaceAll(name, "_", " ")
	name = strings.ReplaceAll(name, "-", " ")

	// Title case each word
	words := strings.Fields(name)
	for i, word := range words {
		if len(word) > 0 {
			words[i] = strings.ToUpper(string(word[0])) + strings.ToLower(word[1:])
		}
	}

	return strings.Join(words, " ")
}
