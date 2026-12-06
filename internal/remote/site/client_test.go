/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package site

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
)

func TestNewClient(t *testing.T) {
	client := NewClient("https://test.frappe.cloud", "api-key", "api-secret")

	if client.BaseURL != "https://test.frappe.cloud" {
		t.Errorf("expected BaseURL https://test.frappe.cloud, got %s", client.BaseURL)
	}

	if client.APIKey != "api-key" {
		t.Errorf("expected APIKey api-key, got %s", client.APIKey)
	}

	if client.APISecret != "api-secret" {
		t.Errorf("expected APISecret api-secret, got %s", client.APISecret)
	}

	if client.HTTPClient == nil {
		t.Error("expected HTTPClient to be initialized")
	}
}

func TestClientPing(t *testing.T) {
	// Create mock server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/method/frappe.ping" {
			t.Errorf("expected path /api/method/frappe.ping, got %s", r.URL.Path)
		}

		// Verify authorization header
		auth := r.Header.Get("Authorization")
		if auth != "token test-key:test-secret" {
			t.Errorf("expected auth header, got %s", auth)
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]string{"message": "pong"}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-key", "test-secret")
	if err := client.Ping(t.Context()); err != nil {
		t.Errorf("Ping failed: %v", err)
	}
}

func TestClientPingError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		if err := json.NewEncoder(w).Encode(map[string]string{"exc_type": "AuthenticationError"}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "bad-key", "bad-secret")
	err := client.Ping(t.Context())
	if err == nil {
		t.Error("expected Ping to fail with bad credentials")
	}
}

func TestClientGetDoc(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// httptest server receives decoded path
		if r.URL.Path != "/api/resource/Custom Field/User-test_field" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}

		if r.Method != http.MethodGet {
			t.Errorf("expected GET, got %s", r.Method)
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"name":      "User-test_field",
				"dt":        "User",
				"fieldname": "test_field",
				"fieldtype": "Data",
			},
		}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "secret")
	doc, err := client.GetDoc(t.Context(), "Custom Field", "User-test_field")
	if err != nil {
		t.Fatalf("GetDoc failed: %v", err)
	}

	if doc["name"] != "User-test_field" {
		t.Errorf("expected name User-test_field, got %v", doc["name"])
	}

	if doc["fieldtype"] != "Data" {
		t.Errorf("expected fieldtype Data, got %v", doc["fieldtype"])
	}
}

func TestClientGetList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// httptest server receives decoded path
		if r.URL.Path != "/api/resource/Client Script" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}

		// Verify filters are passed
		filters := r.URL.Query().Get("filters")
		if filters == "" {
			t.Error("expected filters parameter")
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"name": "Script 1", "dt": "User"},
				{"name": "Script 2", "dt": "Customer"},
			},
		}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "secret")
	docs, err := client.GetList(t.Context(), "Client Script", map[string]any{
		"enabled": 1,
	}, []string{"name", "dt"}, 10)
	if err != nil {
		t.Fatalf("GetList failed: %v", err)
	}

	if len(docs) != 2 {
		t.Errorf("expected 2 docs, got %d", len(docs))
	}
}

// GetAll pages in name order, each page after the last name served, from
// the list's start: a record saved between pages moves no offset.
func TestClientGetAll(t *testing.T) {
	var queries []url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		first, n := 0, 100
		if len(queries) > 1 {
			first, n = 100, 50
		}
		docs := make([]map[string]any, n)
		for i := range n {
			docs[i] = map[string]any{"name": fmt.Sprintf("dt%03d", first+i)}
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"data": docs}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "secret")
	docs, err := client.GetAll(t.Context(), "DocType", map[string]any{"custom": 1}, []string{"module"})
	if err != nil {
		t.Fatalf("GetAll failed: %v", err)
	}
	if len(docs) != 150 || len(queries) != 2 {
		t.Fatalf("got %d docs in %d requests, want 150 in 2", len(docs), len(queries))
	}
	want := []map[string]string{{
		"filters": `[["DocType","custom","=",1]]`, "fields": `["module","name"]`,
		"order_by": "name asc", "limit_start": "0", "limit_page_length": "100",
	}, {
		"filters": `[["DocType","custom","=",1],["DocType","name","\u003e","dt099"]]`, "fields": `["module","name"]`,
		"order_by": "name asc", "limit_start": "0", "limit_page_length": "100",
	}}
	for i, q := range queries {
		for k, v := range want[i] {
			if q.Get(k) != v {
				t.Errorf("page %d: %s = %s, want %s", i+1, k, q.Get(k), v)
			}
		}
	}
}

func TestClientCallMethod(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/method/frappe.utils.change_log.get_versions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}

		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]any{
				"frappe": map[string]any{
					"version": "15.0.0",
				},
			},
		}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "secret")
	result, err := client.CallMethod(t.Context(), "frappe.utils.change_log.get_versions", nil)
	if err != nil {
		t.Fatalf("CallMethod failed: %v", err)
	}

	msg, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("expected map result, got %T", result)
	}

	frappe, ok := msg["frappe"].(map[string]any)
	if !ok {
		t.Fatal("expected frappe in result")
	}

	if frappe["version"] != "15.0.0" {
		t.Errorf("expected version 15.0.0, got %v", frappe["version"])
	}
}

func TestClientInsertDoc(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}

		// Verify body
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}

		if body["fieldname"] != "new_field" {
			t.Errorf("expected fieldname new_field, got %v", body["fieldname"])
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"name":      "User-new_field",
				"fieldname": "new_field",
			},
		}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "secret")
	doc, err := client.InsertDoc(t.Context(), "Custom Field", map[string]any{
		"dt":        "User",
		"fieldname": "new_field",
		"fieldtype": "Data",
	})
	if err != nil {
		t.Fatalf("InsertDoc failed: %v", err)
	}

	if doc["name"] != "User-new_field" {
		t.Errorf("expected name User-new_field, got %v", doc["name"])
	}
}

func TestClientUpdateDoc(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("expected PUT, got %s", r.Method)
		}

		// httptest server receives decoded path
		if r.URL.Path != "/api/resource/Custom Field/User-test_field" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"name":  "User-test_field",
				"label": "Updated Label",
			},
		}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "secret")
	doc, err := client.UpdateDoc(t.Context(), "Custom Field", "User-test_field", map[string]any{
		"label": "Updated Label",
	})
	if err != nil {
		t.Fatalf("UpdateDoc failed: %v", err)
	}

	if doc["label"] != "Updated Label" {
		t.Errorf("expected label Updated Label, got %v", doc["label"])
	}
}

func TestClientDeleteDoc(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("expected DELETE, got %s", r.Method)
		}

		// httptest server receives decoded path
		if r.URL.Path != "/api/resource/Custom Field/User-test_field" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}

		w.WriteHeader(http.StatusOK)
		if err := json.NewEncoder(w).Encode(map[string]string{"message": "ok"}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "secret")
	err := client.DeleteDoc(t.Context(), "Custom Field", "User-test_field")
	if err != nil {
		t.Errorf("DeleteDoc failed: %v", err)
	}
}

func TestClientGetFrappeVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]any{
				"frappe": map[string]any{
					"version": "15.42.0",
					"title":   "Frappe Framework",
				},
			},
		}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "secret")
	version, err := client.GetFrappeVersion(t.Context())
	if err != nil {
		t.Fatalf("GetFrappeVersion failed: %v", err)
	}

	if version != "15.42.0" {
		t.Errorf("expected version 15.42.0, got %s", version)
	}
}

func TestClientGetInstalledApps(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"message": []map[string]any{
				{"app_name": "frappe", "app_version": "15.0.0", "git_branch": "version-15"},
				{"app_name": "erpnext", "app_version": "14.0.0", "git_branch": "version-14"},
			},
		}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "secret")
	apps, err := client.GetInstalledApps(t.Context())
	if err != nil {
		t.Fatalf("GetInstalledApps failed: %v", err)
	}

	if len(apps) != 2 {
		t.Errorf("expected 2 apps, got %d", len(apps))
	}

	if apps[0]["app_name"] != "frappe" {
		t.Errorf("expected first app frappe, got %v", apps[0]["app_name"])
	}
}

func TestClientGetModules(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"name": "Core", "app_name": "frappe"},
				{"name": "Custom", "app_name": "frappe"},
			},
		}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "secret")
	modules, err := client.GetModules(t.Context())
	if err != nil {
		t.Fatalf("GetModules failed: %v", err)
	}

	if len(modules) != 2 {
		t.Errorf("expected 2 modules, got %d", len(modules))
	}
}

func TestClientAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		if err := json.NewEncoder(w).Encode(map[string]any{
			"exc": "Internal Server Error",
		}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "secret")
	_, err := client.GetDoc(t.Context(), "DocType", "Test")
	if err == nil {
		t.Error("expected error for 500 response")
	}
}

func TestIsNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/resource/Server Script/missing" {
			w.WriteHeader(http.StatusNotFound)
			if err := json.NewEncoder(w).Encode(map[string]string{"exc_type": "DoesNotExistError"}); err != nil {
				t.Error(err)
			}
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "secret")

	_, err := client.GetDoc(t.Context(), "Server Script", "missing")
	if err == nil {
		t.Fatal("expected error for missing doc")
	}
	if !IsNotFound(err) {
		t.Errorf("expected IsNotFound to be true for 404, got: %v", err)
	}

	_, err = client.GetDoc(t.Context(), "Server Script", "boom")
	if err == nil {
		t.Fatal("expected error for server failure")
	}
	if IsNotFound(err) {
		t.Errorf("expected IsNotFound to be false for 500, got: %v", err)
	}
}

func TestGetListPageQuery(t *testing.T) {
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.RequestURI
		if _, err := w.Write([]byte(`{"data":[]}`)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	filters := []any{[]any{"Deleted Document", "deleted_doctype", "in", []string{"Client Script"}}}
	fields := []string{"name", "owner"}
	client := NewClient(server.URL, "key", "secret")
	body, err := client.GetListPage(t.Context(), "Deleted Document", ListQuery{
		Filters: filters,
		Fields:  fields,
		OrderBy: "creation asc, name asc",
		Start:   200,
		Length:  100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != `{"data":[]}` {
		t.Errorf("body = %q, want the raw response", body)
	}

	filtersJSON, err := json.Marshal(filters)
	if err != nil {
		t.Fatal(err)
	}
	fieldsJSON, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	params := url.Values{}
	params.Set("filters", string(filtersJSON))
	params.Set("fields", string(fieldsJSON))
	params.Set("order_by", "creation asc, name asc")
	params.Set("limit_page_length", "100")
	params.Set("limit_start", "200")
	want := "/api/resource/Deleted%20Document?" + params.Encode()
	if got != want {
		t.Errorf("request URI\n got %s\nwant %s", got, want)
	}
}

func TestGetListPageRejectsUnencodableFilters(t *testing.T) {
	client := NewClient("http://127.0.0.1:0", "key", "secret")
	if _, err := client.GetListPage(t.Context(), "Version", ListQuery{Filters: func() {}}); err == nil {
		t.Fatal("expected an encode error for a filter JSON cannot hold")
	}
}

// ServerTime is the site's clock as the Date header of a ping answer gives
// it; an answer without one is a site error, never a fallback to this
// machine's clock.
func TestClientServerTime(t *testing.T) {
	siteNow := time.Date(2026, 3, 1, 9, 30, 15, 0, time.UTC)
	withDate := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/method/frappe.ping" {
			t.Errorf("ServerTime asked %s", r.URL.Path)
		}
		if withDate {
			w.Header().Set("Date", siteNow.Format(http.TimeFormat))
		} else {
			w.Header()["Date"] = nil
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]string{"message": "pong"}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client := NewClient(server.URL, "k", "s")

	got, err := client.ServerTime(t.Context())
	if err != nil || !got.Equal(siteNow) {
		t.Errorf("ServerTime = %v, %v; want %v", got, err, siteNow)
	}
	withDate = false
	if got, err := client.ServerTime(t.Context()); err == nil || errs.ToPayload(err).Code != errs.CodeSiteError {
		t.Errorf("ServerTime without a Date header = %v, %v; want a site_error", got, err)
	}
}
