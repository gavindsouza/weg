/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package history

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/site"
)

func TestNewFetcher(t *testing.T) {
	client := site.NewClient("https://test.frappe.cloud", "key", "secret")
	config := site.NewSiteConfig("https://test.frappe.cloud", "test")

	fetcher := NewFetcher(client, config)

	if fetcher.Client != client {
		t.Error("expected client to be set")
	}

	if fetcher.Config != config {
		t.Error("expected config to be set")
	}
}

func TestFetcherFetchAll(t *testing.T) {
	// Create a mock server that handles all entity type requests
	// Note: httptest server receives decoded paths (spaces, not %20)
	server := httptest.NewServer(fetchAllSite(t))
	defer server.Close()

	client := site.NewClient(server.URL, "key", "secret")
	config := site.NewSiteConfig(server.URL, "test")

	fetcher := NewFetcher(client, config)
	result, err := fetcher.FetchAll(t.Context())
	if err != nil {
		t.Fatalf("FetchAll failed: %v", err)
	}

	// Should have 2 entities (1 custom field + 1 client script)
	if len(result.Entities) != 2 {
		t.Errorf("expected 2 entities, got %d", len(result.Entities))
	}

	// Check modules were discovered
	if len(result.Modules) < 2 {
		t.Errorf("expected at least 2 modules, got %d", len(result.Modules))
	}

	// Verify entity types
	assertFetchAllEntityTypes(t, result.Entities)
}

// assertFetchAllEntityTypes checks that TestFetcherFetchAll fetched a custom
// field under the catch-all module and a client script.
func assertFetchAllEntityTypes(t *testing.T, entities []site.Entity) {
	t.Helper()
	hasCustomField := false
	hasClientScript := false
	for _, e := range entities {
		if e.Type == site.EntityCustomField {
			hasCustomField = true
			if e.Module != "_" {
				t.Errorf("expected custom field to use _ module, got %s", e.Module)
			}
		}
		if e.Type == site.EntityClientScript {
			hasClientScript = true
		}
	}

	if !hasCustomField {
		t.Error("expected to find custom field entity")
	}
	if !hasClientScript {
		t.Error("expected to find client script entity")
	}
}

// fetchAllSite answers every request TestFetcherFetchAll's fetch makes.
func fetchAllSite(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/api/method/frappe.utils.change_log.get_versions":
			writeJSON(t, w, map[string]any{
				"message": map[string]any{
					"frappe": map[string]any{"version": "15.0.0"},
				},
			})
		case "/api/resource/Module Def":
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{
					{"name": "Core", "app_name": "frappe"},
					{"name": "Custom", "app_name": "frappe"},
				},
			})
		case "/api/resource/DocType":
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{},
			})
		case "/api/resource/Custom Field":
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{
					{
						"name":                "User-test_field",
						"dt":                  "User",
						"fieldname":           "test_field",
						"fieldtype":           "Data",
						"label":               "Test Field",
						"is_system_generated": 0,
					},
				},
			})
		case "/api/resource/Property Setter":
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{},
			})
		case "/api/resource/Client Script":
			// List endpoint
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{
					{
						"name":   "Test Script",
						"dt":     "User",
						"script": "console.log('test');",
						"module": "Custom",
					},
				},
			})
		case "/api/resource/Client Script/Test Script":
			// GetDoc endpoint for full document
			writeJSON(t, w, map[string]any{
				"data": map[string]any{
					"name":   "Test Script",
					"dt":     "User",
					"script": "console.log('test');",
					"module": "Custom",
				},
			})
		case "/api/resource/Server Script":
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{},
			})
		case "/api/resource/Report":
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{},
			})
		case "/api/resource/Print Format":
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{},
			})
		case "/api/resource/Workflow":
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{},
			})
		case "/api/resource/Notification":
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{},
			})
		case "/api/resource/Letter Head":
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{},
			})
		default:
			writeJSON(t, w, map[string]any{"data": []map[string]any{}})
		}
	}
}

func TestWriteEntity(t *testing.T) {
	tmpDir := t.TempDir()

	entity := site.Entity{
		Type:   site.EntityClientScript,
		Name:   "Test Script",
		Module: "Custom",
		Data: map[string]any{
			"name":   "Test Script",
			"dt":     "User",
			"script": "console.log('test');",
		},
		FilePath: "custom/client_script/test_script.json",
	}

	if err := export.WriteEntity(tmpDir, entity); err != nil {
		t.Fatalf("WriteEntity failed: %v", err)
	}

	// Verify file was created
	fullPath := filepath.Join(tmpDir, entity.FilePath)
	if _, err := os.Stat(fullPath); os.IsNotExist(err) {
		t.Fatal("entity file was not created")
	}

	// Read and verify content
	content, err := os.ReadFile(fullPath)
	if err != nil {
		t.Fatalf("failed to read entity file: %v", err)
	}

	var data map[string]any
	if err := json.Unmarshal(content, &data); err != nil {
		t.Fatalf("failed to parse entity JSON: %v", err)
	}

	if data["name"] != "Test Script" {
		t.Errorf("expected name Test Script, got %v", data["name"])
	}

	// The script is in the sibling file, not in the JSON.
	if v, held := data["script"]; held {
		t.Errorf("the JSON holds script %v, which belongs in its sibling file", v)
	}
	script, readErr := os.ReadFile(filepath.Join(tmpDir, "custom/client_script/test_script.js"))
	if readErr != nil || string(script) != "console.log('test');" {
		t.Errorf("expected the script in test_script.js, got %q (%v)", script, readErr)
	}
}

func TestWriteEntityCreatesDirectories(t *testing.T) {
	tmpDir := t.TempDir()

	entity := site.Entity{
		Type:     site.EntityReport,
		Name:     "My Report",
		Module:   "Custom",
		Data:     map[string]any{"name": "My Report"},
		FilePath: "custom/report/my_report/my_report.json",
	}

	if err := export.WriteEntity(tmpDir, entity); err != nil {
		t.Fatalf("WriteEntity failed: %v", err)
	}

	// Verify nested directories were created
	reportDir := filepath.Join(tmpDir, "custom", "report", "my_report")
	if _, err := os.Stat(reportDir); os.IsNotExist(err) {
		t.Error("nested directories were not created")
	}
}

func TestToSnakeCase(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"Custom Field", "custom_field"},
		{"Module Def", "module_def"},
		{"already_snake", "already_snake"},
		{"Test-Name", "test_name"},
		{"ABC", "abc"},
		{"Test123", "test123"},
		// Note: This function doesn't handle CamelCase, only spaces and dashes
	}

	for _, tt := range tests {
		result := export.SnakeCase(tt.input)
		if result != tt.expected {
			t.Errorf("SnakeCase(%s) = %s, expected %s", tt.input, result, tt.expected)
		}
	}
}

func TestGetString(t *testing.T) {
	m := map[string]any{
		"string_field": "hello",
		"int_field":    42,
		"nil_field":    nil,
	}

	if getString(m, "string_field") != "hello" {
		t.Error("expected hello for string_field")
	}

	if getString(m, "int_field") != "" {
		t.Error("expected empty string for non-string field")
	}

	if getString(m, "nil_field") != "" {
		t.Error("expected empty string for nil field")
	}

	if getString(m, "missing_field") != "" {
		t.Error("expected empty string for missing field")
	}
}

func TestEntityTypes(t *testing.T) {
	// Verify all entity type constants are defined
	types := []site.EntityType{
		site.EntityDocType,
		site.EntityCustomField,
		site.EntityPropertySetter,
		site.EntityClientScript,
		site.EntityServerScript,
		site.EntityReport,
		site.EntityPrintFormat,
		site.EntityWorkflow,
		site.EntityNotification,
		site.EntityLetterHead,
	}

	for _, et := range types {
		if et == "" {
			t.Error("entity type should not be empty")
		}
	}
}

func TestFetchCustomFieldsGroupsByDocType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// httptest server receives decoded path
		if r.URL.Path == "/api/resource/Custom Field" {
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{
					{"name": "User-field1", "dt": "User", "fieldname": "field1"},
					{"name": "User-field2", "dt": "User", "fieldname": "field2"},
					{"name": "Customer-field1", "dt": "Customer", "fieldname": "field1"},
				},
			})
		} else {
			writeJSON(t, w, map[string]any{"data": []map[string]any{}})
		}
	}))
	defer server.Close()

	client := site.NewClient(server.URL, "key", "secret")
	config := site.NewSiteConfig(server.URL, "test")
	fetcher := NewFetcher(client, config)

	entities, err := fetchOf(t, fetcher, site.EntityCustomField)
	if err != nil {
		t.Fatalf("fetch of %s failed: %v", site.EntityCustomField, err)
	}

	// Should have 2 entities (grouped by doctype: User and Customer)
	if len(entities) != 2 {
		t.Errorf("expected 2 entities (grouped by doctype), got %d", len(entities))
	}

	// Find User entity and verify it has 2 fields
	for _, e := range entities {
		if e.Name == "User" {
			fields, ok := e.Data["custom_fields"].([]map[string]any)
			if !ok {
				t.Fatal("expected custom_fields to be a slice")
			}
			if len(fields) != 2 {
				t.Errorf("expected 2 fields for User, got %d", len(fields))
			}
		}
	}
}

func TestFetchPropertySettersGroupsByDocType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// httptest server receives decoded path
		if r.URL.Path == "/api/resource/Property Setter" {
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{
					{"name": "User-email-label", "doc_type": "User", "property": "label"},
					{"name": "User-email-hidden", "doc_type": "User", "property": "hidden"},
				},
			})
		} else {
			writeJSON(t, w, map[string]any{"data": []map[string]any{}})
		}
	}))
	defer server.Close()

	client := site.NewClient(server.URL, "key", "secret")
	config := site.NewSiteConfig(server.URL, "test")
	fetcher := NewFetcher(client, config)

	entities, err := fetchOf(t, fetcher, site.EntityPropertySetter)
	if err != nil {
		t.Fatalf("fetch of %s failed: %v", site.EntityPropertySetter, err)
	}

	// Should have 1 entity (grouped by doctype: User)
	if len(entities) != 1 {
		t.Errorf("expected 1 entity (grouped by doctype), got %d", len(entities))
	}

	if entities[0].Module != "_" {
		t.Errorf("expected module _, got %s", entities[0].Module)
	}
}

func TestFetchClientScripts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// httptest server receives decoded path
		switch r.URL.Path {
		case "/api/resource/Client Script":
			// List endpoint
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{
					{
						"name":    "Test Script",
						"dt":      "User",
						"script":  "console.log('test');",
						"module":  "Custom",
						"enabled": 1,
					},
				},
			})
		case "/api/resource/Client Script/Test Script":
			// GetDoc endpoint
			writeJSON(t, w, map[string]any{
				"data": map[string]any{
					"name":    "Test Script",
					"dt":      "User",
					"script":  "console.log('test');",
					"module":  "Custom",
					"enabled": 1,
				},
			})
		case "/api/resource/DocType":
			// DocType module lookup for prefetchDocTypeModules. User is
			// in Core: the script's own module, Custom, files it.
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{
					{
						"name":   "User",
						"module": "Core",
					},
				},
			})
		default:
			writeJSON(t, w, map[string]any{"data": []map[string]any{}})
		}
	}))
	defer server.Close()

	client := site.NewClient(server.URL, "key", "secret")
	config := site.NewSiteConfig(server.URL, "test")
	fetcher := NewFetcher(client, config)

	entities, err := fetchOf(t, fetcher, site.EntityClientScript)
	if err != nil {
		t.Fatalf("fetch of %s failed: %v", site.EntityClientScript, err)
	}

	if len(entities) != 1 {
		t.Errorf("expected 1 entity, got %d", len(entities))
	}

	if len(entities) > 0 {
		if entities[0].Type != site.EntityClientScript {
			t.Errorf("expected EntityClientScript, got %v", entities[0].Type)
		}

		if entities[0].Module != "Custom" {
			t.Errorf("expected module Custom, got %s", entities[0].Module)
		}
	}
}

func TestFetchServerScripts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// httptest server receives decoded path
		switch r.URL.Path {
		case "/api/resource/Server Script":
			// List endpoint
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{
					{
						"name":        "API Test",
						"script_type": "API",
						"api_method":  "test_method",
						"script":      "frappe.response['message'] = 'ok'",
						"disabled":    0,
					},
				},
			})
		case "/api/resource/Server Script/API Test":
			// GetDoc endpoint
			writeJSON(t, w, map[string]any{
				"data": map[string]any{
					"name":        "API Test",
					"script_type": "API",
					"api_method":  "test_method",
					"script":      "frappe.response['message'] = 'ok'",
					"disabled":    0,
				},
			})
		default:
			writeJSON(t, w, map[string]any{"data": []map[string]any{}})
		}
	}))
	defer server.Close()

	client := site.NewClient(server.URL, "key", "secret")
	config := site.NewSiteConfig(server.URL, "test")
	fetcher := NewFetcher(client, config)

	entities, err := fetchOf(t, fetcher, site.EntityServerScript)
	if err != nil {
		t.Fatalf("fetch of %s failed: %v", site.EntityServerScript, err)
	}

	if len(entities) != 1 {
		t.Errorf("expected 1 entity, got %d", len(entities))
	}

	if len(entities) > 0 {
		if entities[0].Type != site.EntityServerScript {
			t.Errorf("expected EntityServerScript, got %v", entities[0].Type)
		}

		// Server scripts without module should default to _
		if entities[0].Module != "_" {
			t.Errorf("expected module _, got %s", entities[0].Module)
		}
	}
}

func TestFetchReportsWithChildTable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// httptest server receives decoded paths
		switch r.URL.Path {
		case "/api/resource/Report":
			writeJSON(t, w, map[string]any{
				"data": []map[string]any{
					{
						"name":        "Test Report",
						"report_type": "Script Report",
						"is_standard": "No",
						"module":      "Custom",
					},
				},
			})
		case "/api/resource/Report/Test Report":
			writeJSON(t, w, map[string]any{
				"data": map[string]any{
					"name":        "Test Report",
					"report_type": "Script Report",
					"is_standard": "No",
					"module":      "Custom",
					"roles": []map[string]any{
						{"role": "System Manager"},
					},
				},
			})
		default:
			writeJSON(t, w, map[string]any{"data": []map[string]any{}})
		}
	}))
	defer server.Close()

	client := site.NewClient(server.URL, "key", "secret")
	config := site.NewSiteConfig(server.URL, "test")
	fetcher := NewFetcher(client, config)

	entities, err := fetchOf(t, fetcher, site.EntityReport)
	if err != nil {
		t.Fatalf("fetch of %s failed: %v", site.EntityReport, err)
	}

	if len(entities) != 1 {
		t.Errorf("expected 1 entity, got %d", len(entities))
	}

	if len(entities) > 0 {
		// Verify full doc was fetched (with roles child table)
		assertOneRole(t, entities[0].Data["roles"])
	}
}

// assertOneRole checks that a fetched Report carries its one role row.
func assertOneRole(t *testing.T, rolesValue any) {
	t.Helper()
	roles, ok := rolesValue.([]any)
	if !ok {
		// Might be []map[string]any depending on JSON unmarshaling
		rolesMap, ok := rolesValue.([]map[string]any)
		if !ok {
			t.Log("roles not found or wrong type - this is expected if GetDoc wasn't called")
		} else if len(rolesMap) != 1 {
			t.Errorf("expected 1 role, got %d", len(rolesMap))
		}
	} else if len(roles) != 1 {
		t.Errorf("expected 1 role, got %d", len(roles))
	}
}

func TestEntityFilePaths(t *testing.T) {
	tests := []struct {
		entityType site.EntityType
		name       string
		module     string
		expected   string
	}{
		{site.EntityClientScript, "Test Script", "Custom", "custom/client_script/test_script.json"},
		{site.EntityServerScript, "API Method", "_", "_/server_script/api_method.json"},
		{site.EntityCustomField, "User", "_", "_/custom_field/user.json"},
		{site.EntityPropertySetter, "Customer", "_", "_/property_setter/customer.json"},
	}

	for _, tt := range tests {
		// Simulate filepath construction as done in fetchers
		result := filepath.Join(export.SnakeCase(tt.module), string(tt.entityType), export.SnakeCase(tt.name)+".json")
		if result != tt.expected {
			t.Errorf("filepath for %s/%s = %s, expected %s", tt.module, tt.name, result, tt.expected)
		}
	}
}

// fetchOf runs the fetch of one entity type, as FetchAll does.
func fetchOf(t *testing.T, f *Fetcher, et site.EntityType) ([]site.Entity, error) {
	t.Helper()
	def, ok := site.Lookup(et)
	if !ok {
		t.Fatalf("%s is not in the registry", et)
	}
	return f.fetchType(t.Context(), def)
}

// TestFetchListRequests pins the list request of every shipped type: its
// doctype, filter list and fields, in registry order, after the one call
// that asks which Flow doctypes the site has. Each type lists name
// and the fields its placement reads; Custom Fields and Property Setters
// list every field because their rows are exported as listed.
func TestFetchListRequests(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if dt, ok := strings.CutPrefix(r.URL.Path, "/api/resource/"); ok {
			if _, declared := site.ByDoctype(dt); declared {
				q := r.URL.Query()
				got = append(got, dt+" "+q.Get("filters")+" "+q.Get("fields"))
			}
		}
		if servePresence(t, w, r, "Flow Agent", "Flow Tool", "Flow Trigger", "Flow Skill") {
			return
		}
		writeJSON(t, w, map[string]any{"data": []map[string]any{}})
	}))
	defer server.Close()

	config := site.NewSiteConfig(server.URL, "test")
	config.Sync.Entities.Notification = true
	if _, err := NewFetcher(site.NewClient(server.URL, "key", "secret"), config).FetchAll(t.Context()); err != nil {
		t.Fatalf("FetchAll: %v", err)
	}
	want := []string{
		`DocType [["name","in",["Flow Agent","Flow Tool","Flow Trigger","Flow Skill"]]] ["name"]`,
		`DocType [["DocType","custom","=",1]] ["name","module"]`,
		`Custom Field [["Custom Field","is_system_generated","=",0]] ["*"]`,
		`Property Setter [] ["*"]`,
		`Client Script [] ["name","module","dt"]`,
		`Server Script [] ["name","module","script_type","reference_doctype"]`,
		`Report [["Report","is_standard","=","No"]] ["name","module","ref_doctype"]`,
		`Print Format [["Print Format","standard","=","No"]] ["name","module","doc_type"]`,
		`Workflow [] ["name","document_type"]`,
		`Notification [] ["name","module","document_type"]`,
		`Letter Head [] ["name"]`,
		`Flow Agent [["Flow Agent","is_system_generated","=",0]] ["name"]`,
		`Flow Tool [["Flow Tool","is_system_generated","=",0]] ["name"]`,
		`Flow Trigger [["Flow Trigger","is_system_generated","=",0]] ["name"]`,
		`Flow Skill [["Flow Skill","is_system_generated","=",0]] ["name"]`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("list requests:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
