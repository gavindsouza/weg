package target

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/remote/site/sitetest"
)

// remote opens the REST verbs on s with a key from the environment.
func remote(t *testing.T, s *sitetest.Site) Site {
	t.Helper()
	got, _, err := Open(context.Background(), Options{URL: s.URL(), Getenv: env(t)})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return got
}

// requests returns the requests s received after the first skip.
func requests(s *sitetest.Site, skip int) []sitetest.Request {
	return s.Requests()[skip:]
}

func TestListSendsTheQuery(t *testing.T) {
	s := sitetest.New(t)
	s.Seed("ToDo", "T1", map[string]any{"status": "Open", "priority": 2})
	s.Seed("ToDo", "T2", map[string]any{"status": "Open", "priority": 1})
	s.Seed("ToDo", "T3", map[string]any{"status": "Closed", "priority": 3})
	before := len(s.Requests())

	docs, err := remote(t, s).List(context.Background(), "ToDo", frappe.ListQuery{
		Filters: map[string]any{"status": "Open"}, Fields: []string{"name", "priority"},
		OrderBy: "priority asc", Limit: 1,
	})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(docs) != 1 || docs[0]["name"] != "T2" || docs[0]["priority"] != json.Number("1") {
		t.Fatalf("docs = %v, want T2 with its priority as a number", docs)
	}
	reqs := requests(s, before)
	if len(reqs) != 1 || reqs[0].Method != http.MethodGet || reqs[0].Path != "/api/resource/ToDo" {
		t.Fatalf("requests = %+v, want one GET of the ToDo list", reqs)
	}
	q, err := url.ParseQuery(reqs[0].Query)
	if err != nil {
		t.Fatal(err)
	}
	for param, want := range map[string]string{
		"filters": `{"status":"Open"}`, "fields": `["name","priority"]`,
		"order_by": "priority asc", "limit_page_length": "1", "limit_start": "0",
	} {
		if got := q.Get(param); got != want {
			t.Errorf("%s = %q, want %q", param, got, want)
		}
	}
}

func TestListDefaultsToNamesOfEveryMatch(t *testing.T) {
	s := sitetest.New(t)
	before := len(s.Requests())
	docs, err := remote(t, s).List(context.Background(), "ToDo", frappe.ListQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if docs == nil || len(docs) != 0 {
		t.Errorf("docs = %#v, want an empty list", docs)
	}
	q, err := url.ParseQuery(requests(s, before)[0].Query)
	if err != nil {
		t.Fatal(err)
	}
	for param, want := range map[string]string{"filters": "[]", "fields": `["name"]`, "limit_page_length": "0"} {
		if got := q.Get(param); got != want {
			t.Errorf("%s = %q, want %q", param, got, want)
		}
	}
}

func TestGetInsertDeleteAndCall(t *testing.T) {
	s := sitetest.New(t)
	ctx := context.Background()
	r := remote(t, s)

	saved, err := r.Insert(ctx, "ToDo", map[string]any{"name": "T1", "description": "write tests"})
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if saved["name"] != "T1" || saved["modified"] == nil {
		t.Errorf("Insert returned %v, want the saved document", saved)
	}
	doc, err := r.Get(ctx, "ToDo", "T1")
	if err != nil || doc["description"] != "write tests" {
		t.Fatalf("Get = %v, %v", doc, err)
	}
	if err = r.Delete(ctx, "ToDo", "T1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := s.Get("ToDo", "T1"); ok {
		t.Error("the document is still on the site")
	}
	pong, err := r.Call(ctx, "frappe.ping", map[string]any{})
	if err != nil || pong != "pong" {
		t.Fatalf("Call = %v, %v; want pong", pong, err)
	}
	writes := s.Writes()
	var got []string
	for _, w := range writes {
		got = append(got, w.Method+" "+w.Path)
	}
	want := []string{
		"POST /api/resource/ToDo", "DELETE /api/resource/ToDo/T1", "POST /api/method/frappe.ping",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("writes = %q, want %q", got, want)
	}
}

// invoice seeds Sales Invoice INV-001 and returns its modified.
func invoice(t *testing.T, s *sitetest.Site) string {
	t.Helper()
	s.Seed("Sales Invoice", "INV-001", map[string]any{"status": "Unpaid"})
	doc, _ := s.Get("Sales Invoice", "INV-001")
	modified, _ := doc["modified"].(string)
	if modified == "" {
		t.Fatal("the seeded invoice has no modified")
	}
	return modified
}

const invoicePath = "/api/resource/Sales Invoice/INV-001"

func TestUpdateWithoutModifiedUsesTheSitesCurrentValue(t *testing.T) {
	s := sitetest.New(t)
	current := invoice(t, s)
	r := remote(t, s)
	before := len(s.Requests())

	saved, err := r.Update(context.Background(), "Sales Invoice", "INV-001", map[string]any{"status": "Paid"})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if saved["status"] != "Paid" {
		t.Errorf("Update returned %v", saved)
	}
	reqs := requests(s, before)
	if len(reqs) != 2 || reqs[0].Method != http.MethodGet || reqs[0].Path != invoicePath ||
		reqs[1].Method != http.MethodPut || reqs[1].Path != invoicePath {
		t.Fatalf("requests = %+v, want a GET then a PUT of the invoice", reqs)
	}
	if got := reqs[1].Body["modified"]; got != current {
		t.Fatalf("PUT modified = %v, want the site's current %s", got, current)
	}
}

func TestUpdateKeepsTheModifiedTheUserGave(t *testing.T) {
	s := sitetest.New(t)
	current := invoice(t, s)
	r := remote(t, s)
	before := len(s.Requests())

	_, err := r.Update(context.Background(), "Sales Invoice", "INV-001",
		map[string]any{"status": "Paid", "modified": current})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	reqs := requests(s, before)
	if len(reqs) != 1 || reqs[0].Method != http.MethodPut || reqs[0].Body["modified"] != current {
		t.Fatalf("requests = %+v, want one PUT carrying modified %s", reqs, current)
	}
}

func TestStaleModifiedIsRefusedWithExit3(t *testing.T) {
	s := sitetest.New(t)
	invoice(t, s)
	r := remote(t, s)
	before := len(s.Requests())
	stale := "2026-11-30 09:00:00.000000"

	_, err := r.Update(context.Background(), "Sales Invoice", "INV-001",
		map[string]any{"status": "Paid", "modified": stale})
	if errs.ExitCode(err) != errs.ExitRefused || code(err) != errs.CodeSiteChanged {
		t.Fatalf("err = %v (exit %d), want site_changed with exit 3", err, errs.ExitCode(err))
	}
	if !strings.Contains(err.Error(), "Frappe TimestampMismatchError: Document has been modified") {
		t.Errorf("message %q lacks the exception type and the site's message", err)
	}
	reqs := requests(s, before)
	if len(reqs) != 1 || reqs[0].Method != http.MethodPut || reqs[0].Body["modified"] != stale {
		t.Fatalf("requests = %+v, want one PUT carrying the given modified", reqs)
	}
	if doc, _ := s.Get("Sales Invoice", "INV-001"); doc["status"] != "Unpaid" {
		t.Error("a refused update changed the invoice")
	}
}

func TestSiteErrorsKeepTheirCodes(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		excType  string
		code     string
		exit     int
		contains string
	}{
		{
			"missing", http.StatusNotFound, "DoesNotExistError", errs.CodeNotFound, errs.ExitFailure,
			"get ToDo T1: Frappe DoesNotExistError: gone",
		},
		{
			"no permission", http.StatusForbidden, "PermissionError", errs.CodePermissionDenied, errs.ExitFailure,
			"get ToDo T1: Frappe PermissionError: gone",
		},
		{
			"refused key", http.StatusUnauthorized, "AuthenticationError", errs.CodeSiteAuth, errs.ExitFailure,
			"get ToDo T1: the site refused the API key (HTTP 401): Frappe AuthenticationError: gone",
		},
		{
			"forbidden without a type", http.StatusForbidden, "", errs.CodeSiteAuth, errs.ExitFailure,
			"the site refused the API key (HTTP 403): gone",
		},
		{
			"validation", http.StatusExpectationFailed, "ValidationError", errs.CodeSiteError, errs.ExitFailure,
			"get ToDo T1: the site answered HTTP 417: Frappe ValidationError: gone",
		},
		{
			"server", http.StatusInternalServerError, "", errs.CodeSiteError, errs.ExitFailure,
			"get ToDo T1: the site answered HTTP 500: gone",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := sitetest.New(t)
			s.FailOn(http.MethodGet, "ToDo", "T1", tc.status, tc.excType, "gone")
			_, err := remote(t, s).Get(context.Background(), "ToDo", "T1")
			if code(err) != tc.code || errs.ExitCode(err) != tc.exit {
				t.Fatalf("err = %v (code %s, exit %d), want %s with exit %d",
					err, code(err), errs.ExitCode(err), tc.code, tc.exit)
			}
			if got := err.Error(); !strings.HasSuffix(got, tc.contains) {
				t.Errorf("message %q does not end with %q", got, tc.contains)
			}
			if frappe.Traceback(err) == "" {
				t.Error("the site's exception text is not kept for --debug")
			}
		})
	}
}

func TestAnUnreachableSiteIsRetryable(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	got, _, err := Open(context.Background(), Options{URL: gone.URL, Getenv: env(t)})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	_, err = got.Get(context.Background(), "ToDo", "T1")
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeSiteUnreachable || !e.Retryable {
		t.Fatalf("err = %v, want a retryable %s", err, errs.CodeSiteUnreachable)
	}
}
