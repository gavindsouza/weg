package sitetest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/pull"
	"github.com/gavindsouza/weg/internal/run"
)

// recorder is a testing.TB that records Errorf instead of failing, so a test
// can assert that the site flagged something.
type recorder struct {
	*testing.T
	errors []string
}

func (r *recorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

type events struct{}

func (events) Event(pull.Event) {}

// call sends one request to the site and decodes the JSON reply.
func call(t *testing.T, s *Site, method, path string, body map[string]any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), method, s.URL()+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func docPath(doctype, name string) string {
	return "/api/resource/" + url.PathEscape(doctype) + "/" + url.PathEscape(name)
}

// seeded is a site holding one Task and the Project it links.
func seeded(t *testing.T) *Site {
	t.Helper()
	s := New(t)
	s.Seed("Project", "Alpha", map[string]any{})
	s.Seed("Task", "T1", map[string]any{"title": "one", "project": "Alpha"})
	s.Link("Task", "project", "Project")
	return s
}

// modifiedOf is the modified of Task T1.
func modifiedOf(t *testing.T, s *Site) any {
	t.Helper()
	doc, ok := s.Get("Task", "T1")
	if !ok {
		t.Fatalf("site has no Task T1")
	}
	return doc["modified"]
}

func TestCloneThroughTheFakeSite(t *testing.T) {
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "Test", "GIT_AUTHOR_EMAIL": "test@example.com",
		"GIT_COMMITTER_NAME": "Test", "GIT_COMMITTER_EMAIL": "test@example.com",
	} {
		t.Setenv(k, v)
	}
	s := New(t)
	s.Seed("Server Script", "Calc", map[string]any{
		"module": "Projects", "script_type": "API", "api_method": "calc", "script": "x = 2",
	})
	dir := filepath.Join(t.TempDir(), "site")
	err := pull.Clone(t.Context(), []string{s.URL(), dir}, pull.CloneOptions{
		APIKey: "key", APISecret: "secret", NonInteractive: true, Events: events{}, Runner: run.Exec{},
		Exclude: "doctype,custom_field,property_setter,client_script,report," +
			"print_format,workflow,notification,workspace,letter_head,flow_agent,flow_tool,flow_trigger,flow_skill",
	})
	if err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "*", "server_script", "calc.json"))
	if len(matches) != 1 {
		t.Fatalf("clone wrote %v, want one calc.json", matches)
	}
	data, _ := os.ReadFile(matches[0])
	if !strings.Contains(string(data), `"api_method": "calc"`) {
		t.Errorf("calc.json = %s", data)
	}
}

func TestUpdateWithoutModifiedIsFlagged(t *testing.T) {
	rec := &recorder{T: t}
	s := New(rec)
	s.Seed("Task", "T1", map[string]any{"title": "one"})
	status, _ := call(t, s, http.MethodPut, docPath("Task", "T1"), map[string]any{"title": "two"})
	if status != http.StatusOK {
		t.Errorf("status = %d, want 200: Frappe applies it", status)
	}
	if len(rec.errors) != 1 || rec.errors[0] != "PUT Task/T1 without modified" {
		t.Errorf("errors = %q", rec.errors)
	}
	if doc, _ := s.Get("Task", "T1"); doc["title"] != "two" {
		t.Errorf("title = %v, want the update applied", doc["title"])
	}
}

func TestStaleModifiedIsRefused(t *testing.T) {
	s := seeded(t)
	stale := modifiedOf(t, s)
	s.Set("Task", "T1", "title", "edited on the site")
	status, out := call(t, s, http.MethodPut, docPath("Task", "T1"),
		map[string]any{"title": "mine", "modified": stale})
	if status != http.StatusExpectationFailed || out["exc_type"] != "TimestampMismatchError" {
		t.Fatalf("got %d %v, want 417 TimestampMismatchError", status, out)
	}
	if _, ok := out["_server_messages"].(string); !ok {
		t.Errorf("_server_messages = %#v, want a string", out["_server_messages"])
	}
	if doc, _ := s.Get("Task", "T1"); doc["title"] != "edited on the site" {
		t.Errorf("the refused update changed the document: %v", doc)
	}
}

func TestUpdateReplacesTablesAndNamesRows(t *testing.T) {
	s := New(t)
	s.Seed("Task", "T1", map[string]any{"title": "one", "items": []any{
		map[string]any{"name": "old1", "item": "a"}, map[string]any{"name": "old2", "item": "b"},
	}})
	before := modifiedOf(t, s)
	status, out := call(t, s, http.MethodPut, docPath("Task", "T1"), map[string]any{
		"modified": before, "items": []any{map[string]any{"item": "c"}, map[string]any{"name": "keep", "item": "d"}},
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d: %v", status, out)
	}
	doc, _ := s.Get("Task", "T1")
	rows, _ := doc["items"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows = %v, want the list replaced", rows)
	}
	first, _ := rows[0].(map[string]any)
	second, _ := rows[1].(map[string]any)
	if first["name"] == "" || first["name"] == nil || second["name"] != "keep" || first["parent"] != "T1" {
		t.Errorf("rows = %v, want a generated name, a kept name and the parent", rows)
	}
	if doc["modified"] == before || doc["title"] != "one" {
		t.Errorf("modified %v after %v, title %v", doc["modified"], before, doc["title"])
	}
	if data, _ := out["data"].(map[string]any); data["modified"] != doc["modified"] {
		t.Errorf("reply data = %v", out)
	}
}

func TestInsertAndDuplicate(t *testing.T) {
	s := New(t)
	status, out := call(t, s, http.MethodPost, "/api/resource/Task", map[string]any{"name": "T1", "title": "one"})
	if status != http.StatusOK {
		t.Fatalf("insert: %d %v", status, out)
	}
	doc, ok := s.Get("Task", "T1")
	if !ok || doc["owner"] != "Administrator" || doc["creation"] == nil || doc["docstatus"] != float64(0) {
		t.Fatalf("stored = %v", doc)
	}
	status, out = call(t, s, http.MethodPost, "/api/resource/Task", map[string]any{"name": "T1", "title": "again"})
	if status != http.StatusConflict || out["exc_type"] != "DuplicateEntryError" {
		t.Errorf("got %d %v, want 409 DuplicateEntryError", status, out)
	}
	if doc, _ := s.Get("Task", "T1"); doc["title"] != "one" {
		t.Errorf("duplicate changed the document: %v", doc)
	}
}

func TestMissingLinkTargetIsRefused(t *testing.T) {
	s := seeded(t)
	s.LinkRow("Task", "items", "owner_ref", "Project")
	before := modifiedOf(t, s)

	status, out := call(t, s, http.MethodPut, docPath("Task", "T1"), map[string]any{"modified": before, "project": "Nope"})
	if status != http.StatusExpectationFailed || out["exc_type"] != "LinkValidationError" ||
		!strings.Contains(fmt.Sprint(out["exception"]), "Could not find Project: Nope") {
		t.Errorf("link: got %d %v", status, out)
	}
	status, out = call(t, s, http.MethodPut, docPath("Task", "T1"), map[string]any{
		"modified": before, "items": []any{map[string]any{"owner_ref": "Ghost"}},
	})
	if status != http.StatusExpectationFailed ||
		!strings.Contains(fmt.Sprint(out["_server_messages"]), "Could not find Project: Ghost") {
		t.Errorf("row link: got %d %v", status, out)
	}
	status, _ = call(t, s, http.MethodPost, "/api/resource/Task", map[string]any{"name": "T2", "project": "Nope"})
	if status != http.StatusExpectationFailed {
		t.Errorf("insert: status = %d, want 417", status)
	}
	if _, ok := s.Get("Task", "T2"); ok {
		t.Error("the refused insert created the document")
	}
	if doc, _ := s.Get("Task", "T1"); doc["project"] != "Alpha" || doc["modified"] != before {
		t.Errorf("a refused update changed the document: %v", doc)
	}
}

func TestDelete(t *testing.T) {
	s := seeded(t)
	if status, _ := call(t, s, http.MethodDelete, docPath("Task", "Nope"), nil); status != http.StatusNotFound {
		t.Errorf("missing: status = %d, want 404", status)
	}
	status, out := call(t, s, http.MethodDelete, docPath("Project", "Alpha"), nil)
	if status != http.StatusExpectationFailed || out["exc_type"] != "LinkExistsError" {
		t.Errorf("linked: got %d %v, want 417 LinkExistsError", status, out)
	}
	if _, ok := s.Get("Project", "Alpha"); !ok {
		t.Error("the refused delete removed the document")
	}
	if status, _ = call(t, s, http.MethodDelete, docPath("Task", "T1"), nil); status != http.StatusAccepted {
		t.Fatalf("delete: status = %d, want 202", status)
	}
	if _, ok := s.Get("Task", "T1"); ok {
		t.Error("the document survived its delete")
	}
	_, list := call(t, s, http.MethodGet, "/api/resource/Deleted Document?filters="+
		url.QueryEscape(`{"deleted_doctype":"Task"}`), nil)
	rows, _ := list["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("Deleted Document rows = %v", list)
	}
	row, _ := rows[0].(map[string]any)
	if row["deleted_name"] != "T1" || row["owner"] == nil || row["creation"] == nil ||
		!strings.Contains(fmt.Sprint(row["data"]), `"title":"one"`) {
		t.Errorf("row = %v", row)
	}
	if status, _ = call(t, s, http.MethodDelete, docPath("Project", "Alpha"), nil); status != http.StatusAccepted {
		t.Errorf("after the task went, delete: status = %d, want 202", status)
	}
}

func TestFailOnTakesPrecedence(t *testing.T) {
	s := seeded(t)
	s.FailOn(http.MethodPut, "Task", "T1", http.StatusInternalServerError, "ValidationError", "boom")
	before := modifiedOf(t, s)
	status, out := call(t, s, http.MethodPut, docPath("Task", "T1"), map[string]any{"modified": before, "title": "x"})
	if status != http.StatusInternalServerError || out["exc_type"] != "ValidationError" {
		t.Fatalf("got %d %v", status, out)
	}
	if doc, _ := s.Get("Task", "T1"); doc["title"] != "one" {
		t.Errorf("a failed write changed the document: %v", doc)
	}
	s.ClearFailures()
	status, _ = call(t, s, http.MethodPut, docPath("Task", "T1"), map[string]any{"modified": before, "title": "x"})
	if status != http.StatusOK {
		t.Errorf("after ClearFailures: status = %d", status)
	}
}

func TestUnknownEndpointFailsTheTest(t *testing.T) {
	rec := &recorder{T: t}
	s := New(rec)
	status, _ := call(t, s, http.MethodGet, "/api/method/frappe.nothing", nil)
	if status != http.StatusNotFound || len(rec.errors) != 1 || !strings.Contains(rec.errors[0], "frappe.nothing") {
		t.Errorf("status %d, errors %q", status, rec.errors)
	}
}

func TestRequestLogAndBeforeWrite(t *testing.T) {
	s := seeded(t)
	stale := modifiedOf(t, s)
	s.BeforeWrite(func(Request) { s.Set("Task", "T1", "title", "changed in between") })
	call(t, s, http.MethodGet, docPath("Task", "T1"), nil)
	status, out := call(t, s, http.MethodPut, docPath("Task", "T1"), map[string]any{"modified": stale, "title": "mine"})
	if status != http.StatusExpectationFailed || out["exc_type"] != "TimestampMismatchError" {
		t.Errorf("hook change: got %d %v", status, out)
	}
	writes := s.Writes()
	if len(writes) != 1 || writes[0].Method != http.MethodPut || writes[0].Path != "/api/resource/Task/T1" ||
		writes[0].Body["title"] != "mine" {
		t.Errorf("writes = %+v", writes)
	}
	if all := s.Requests(); len(all) != 2 || all[0].Method != http.MethodGet {
		t.Errorf("requests = %+v", all)
	}
}

func TestDocTypesVersionAndMeta(t *testing.T) {
	s := New(t)
	_, out := call(t, s, http.MethodGet, "/api/resource/DocType?filters="+
		url.QueryEscape(`[["name","in",["Flow Agent","Flow Tool","Task"]]]`), nil)
	if rows, _ := out["data"].([]any); len(rows) != 2 {
		t.Errorf("v16 lists %v, want the two Flow doctypes asked for", out)
	}
	s.SetDocTypes()
	_, out = call(t, s, http.MethodGet, "/api/resource/DocType", nil)
	if rows, _ := out["data"].([]any); len(rows) != 0 {
		t.Errorf("v15 lists %v", out)
	}
	s.SetVersion("15.9.0")
	_, out = call(t, s, http.MethodPost, "/api/method/frappe.utils.change_log.get_versions", nil)
	if fmt.Sprint(out) != "map[message:map[frappe:map[title:Frappe Framework version:15.9.0]]]" {
		t.Errorf("versions = %v", out)
	}
	s.SetMeta("Task", map[string]Field{"items": {Type: "Table", Options: "Task Item"}})
	s.SetMeta("Task Item", map[string]Field{"item": {Type: "Data"}})
	_, out = call(t, s, http.MethodGet, "/api/method/frappe.desk.form.load.getdoctype?doctype=Task", nil)
	if docs, _ := out["docs"].([]any); len(docs) != 2 {
		t.Errorf("meta docs = %v, want Task and its child", out)
	}
}
