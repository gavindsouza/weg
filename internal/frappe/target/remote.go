package target

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// openRemote looks up the credential for w's site and returns its REST
// verbs. exportDir is the export's root, whose own credential file is
// read, or "" for --url. --site and --user are refused: they name a site
// and a user on a local bench, and on a remote site the API key decides
// who acts.
func openRemote(ctx context.Context, o Options, w Where, exportDir string) (Site, error) {
	if o.Site != "" || o.User != "" {
		return nil, errs.Usage(errs.CodeUsage,
			"--site and --user apply to a local bench; on "+w.String()+" the API key decides the user")
	}
	c, err := creds.ForEnv(o.Getenv, o.Warn).Lookup(ctx, creds.Request{
		Host: site.ExtractHost(w.URL), ExportDir: exportDir,
		Key: o.APIKey, Secret: creds.Secret(o.APISecret),
	})
	if err != nil {
		return nil, err
	}
	return remoteSite{c: site.NewClient(w.URL, c.Key, c.Secret.Reveal())}, nil
}

// remoteSite serves the verbs over a site's REST API.
type remoteSite struct {
	c *site.Client
}

func (r remoteSite) Get(ctx context.Context, doctype, name string) (map[string]any, error) {
	doc, err := r.c.GetDoc(ctx, doctype, name)
	if err != nil {
		return nil, remoteError("get "+doctype+" "+name, err)
	}
	return doc, nil
}

func (r remoteSite) List(ctx context.Context, doctype string, q frappe.ListQuery) ([]map[string]any, error) {
	op := "list " + doctype
	fields := q.Fields
	if len(fields) == 0 {
		fields = []string{"name"}
	}
	filters := q.Filters
	if filters == nil {
		filters = []any{}
	}
	body, err := r.c.GetListPage(ctx, doctype, site.ListQuery{
		Filters: filters, Fields: fields, OrderBy: q.OrderBy, Length: q.Limit,
	})
	if err != nil {
		return nil, remoteError(op, err)
	}
	var page struct {
		Data []map[string]any `json:"data"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&page); err != nil {
		return nil, errs.Failure(errs.CodeSiteError, op+": decode the site's answer", err)
	}
	if page.Data == nil {
		page.Data = []map[string]any{}
	}
	return page.Data, nil
}

func (r remoteSite) Insert(ctx context.Context, doctype string, doc map[string]any) (map[string]any, error) {
	saved, err := r.c.InsertDoc(ctx, doctype, doc)
	if err != nil {
		return nil, remoteError("insert "+doctype, err)
	}
	return saved, nil
}

// Update sends patch with the modified it is based on: the patch's own,
// else the one the site holds now, read first. Frappe skips its conflict
// check for a write without one, so a patch without modified is based on
// the current document rather than sent unchecked.
func (r remoteSite) Update(ctx context.Context, doctype, name string, patch map[string]any) (map[string]any, error) {
	op := "update " + doctype + " " + name
	modified, _ := patch["modified"].(string)
	if modified == "" {
		current, err := r.c.GetDoc(ctx, doctype, name)
		if err != nil {
			return nil, remoteError(op, err)
		}
		modified, _ = current["modified"].(string)
	}
	saved, err := r.c.UpdateDoc(ctx, doctype, name, patch, modified)
	if err != nil {
		return nil, remoteError(op, err)
	}
	return saved, nil
}

func (r remoteSite) Delete(ctx context.Context, doctype, name string) error {
	if err := r.c.DeleteDoc(ctx, doctype, name); err != nil {
		return remoteError("delete "+doctype+" "+name, err)
	}
	return nil
}

func (r remoteSite) Call(ctx context.Context, method string, kwargs map[string]any) (any, error) {
	result, err := r.c.CallMethod(ctx, method, kwargs)
	if err != nil {
		return nil, remoteError("call "+method, err)
	}
	return result, nil
}

// remoteError gives a failed REST call the code the helper would give the
// same Frappe exception: a missing document is not_found, a stale modified
// is site_changed (exit 3) and a PermissionError is permission_denied.
// Any other answer keeps the code site.Classify gives it. The message
// carries the exception type and what the site told the user; the cause
// is a *frappe.Exception whose Traceback holds the site's exception text,
// which only --debug shows.
func remoteError(op string, err error) error {
	apiErr, ok := errors.AsType[*site.APIError](err)
	if !ok {
		return site.Classify(op, err)
	}
	exc := exception(apiErr)
	msg := op + ": " + describe(exc)
	var e *errs.Error
	switch {
	case site.IsNotFound(err):
		e = errs.Failure(errs.CodeNotFound, msg, nil)
	case site.IsTimestampMismatch(err):
		e = errs.Refused(errs.CodeSiteChanged, msg)
	case site.IsForbidden(err) && apiErr.ExcType == "PermissionError":
		e = errs.Failure(errs.CodePermissionDenied, msg, nil)
	default:
		classified := site.Classify(op, err)
		ce, isErr := errors.AsType[*errs.Error](classified)
		if !isErr {
			return classified
		}
		c := *ce
		c.Message = ce.Message + ": " + describe(exc)
		e = &c
	}
	// Set after construction, as frappe's own mapping does, so the layer
	// check never reads a frappe type flowing into errs.
	e.Err = exc
	return e
}

// exception restates a site's error answer as the exception the helper
// would report. With no message from the site, the message is the HTTP
// status.
func exception(apiErr *site.APIError) *frappe.Exception {
	text := strings.Join(apiErr.Messages, "; ")
	if text == "" {
		text = fmt.Sprintf("HTTP %d", apiErr.StatusCode)
	}
	return &frappe.Exception{Type: apiErr.ExcType, Message: text, Traceback: apiErr.Message}
}

// describe reads "Frappe <Type>: <message>", or the message alone when the
// site named no exception type. Either form ends with exc.Error() or its
// message, so errs.Error does not repeat the cause.
func describe(exc *frappe.Exception) string {
	if exc.Type == "" {
		return exc.Message
	}
	return "Frappe " + exc.Type + ": " + exc.Message
}
