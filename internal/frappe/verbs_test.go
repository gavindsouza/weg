package frappe

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

// cannedHelper is a bench whose python saves the request it reads, prints
// a line as chatty Frappe code would, and answers with a fixed reply on
// descriptor 3.
type cannedHelper struct {
	*helperFixture
	requestPath string
	replyPath   string
}

func newCannedHelper(t *testing.T) *cannedHelper {
	t.Helper()
	dir := t.TempDir()
	h := &cannedHelper{
		requestPath: filepath.Join(dir, "request.json"),
		replyPath:   filepath.Join(dir, "reply.json"),
	}
	h.helperFixture = newHelperFixture(t, "cat > '"+h.requestPath+"'\n"+
		"echo 'printed by frappe'\n"+
		"cat '"+h.replyPath+"' >&3\n")
	return h
}

// answer sets the reply data for the next call.
func (h *cannedHelper) answer(t *testing.T, data string) {
	t.Helper()
	writeFile(t, h.replyPath, `{"ok":true,"channel":"fd3","data":`+data+"}\n", 0o600)
}

// fail sets an exception reply for the next call.
func (h *cannedHelper) fail(t *testing.T, excType, message string) {
	t.Helper()
	exc, err := json.Marshal(Exception{Type: excType, Message: message, Traceback: "Traceback: " + excType})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, h.replyPath, `{"ok":false,"channel":"fd3","error":`+string(exc)+"}\n", 0o600)
}

// request returns the verb and the args JSON the helper received.
func (h *cannedHelper) request(t *testing.T) (verb, args string) {
	t.Helper()
	data, err := os.ReadFile(h.requestPath)
	if err != nil {
		t.Fatal(err)
	}
	var req struct {
		Verb     string          `json:"verb"`
		Site     string          `json:"site"`
		SitesDir string          `json:"sites_dir"`
		Args     json.RawMessage `json:"args"`
	}
	if err := json.Unmarshal(data, &req); err != nil {
		t.Fatalf("request %s: %v", data, err)
	}
	if req.Site != "site1" || req.SitesDir != filepath.Join(h.dir, "sites") {
		t.Errorf("request site %q sites_dir %q", req.Site, req.SitesDir)
	}
	return req.Verb, string(req.Args)
}

func TestVerbRequestsAndReplies(t *testing.T) {
	ctx := context.Background()
	doc := map[string]any{"name": "t1", "count": json.Number("12345678901234567890")}
	tests := []struct {
		name  string
		reply string
		run   func(c *Client) (any, error)
		verb  string
		args  string
		want  any
	}{
		{
			name: "get", reply: `{"name":"t1","count":12345678901234567890}`,
			run:  func(c *Client) (any, error) { return c.Get(ctx, "ToDo", "t1") },
			verb: "get", args: `{"doctype":"ToDo","name":"t1"}`, want: doc,
		},
		{
			name: "list", reply: `[{"name":"a"},{"name":"b"}]`,
			run: func(c *Client) (any, error) {
				return c.List(ctx, "ToDo", ListQuery{
					Filters: map[string]any{"status": "Open"}, Fields: []string{"name"},
					Limit: 5, OrderBy: "modified desc",
				})
			},
			verb: "list",
			args: `{"doctype":"ToDo","filters":{"status":"Open"},"fields":["name"],"limit":5,"order_by":"modified desc"}`,
			want: []map[string]any{{"name": "a"}, {"name": "b"}},
		},
		{
			name: "list with defaults", reply: `[]`,
			run:  func(c *Client) (any, error) { return c.List(ctx, "ToDo", ListQuery{}) },
			verb: "list", args: `{"doctype":"ToDo","filters":null,"fields":null,"limit":0,"order_by":""}`,
			want: []map[string]any{},
		},
		{
			name: "insert", reply: `{"name":"t1","count":12345678901234567890}`,
			run: func(c *Client) (any, error) {
				return c.Insert(ctx, "ToDo", map[string]any{"description": "$HOME `id` 'x'"})
			},
			verb: "insert", args: `{"doctype":"ToDo","doc":{"description":"$HOME ` + "`id`" + ` 'x'"}}`, want: doc,
		},
		{
			name: "update", reply: `{"name":"t1","count":12345678901234567890}`,
			run: func(c *Client) (any, error) {
				return c.Update(ctx, "ToDo", "t1", map[string]any{"modified": "2026-01-01 00:00:00"})
			},
			verb: "update", args: `{"doctype":"ToDo","name":"t1","patch":{"modified":"2026-01-01 00:00:00"}}`, want: doc,
		},
		{
			name: "delete", reply: `{"doctype":"ToDo","name":"t1","deleted":true}`,
			run:  func(c *Client) (any, error) { return nil, c.Delete(ctx, "ToDo", "t1") },
			verb: "delete", args: `{"doctype":"ToDo","name":"t1"}`, want: nil,
		},
		{
			name: "call", reply: `"pong"`,
			run: func(c *Client) (any, error) {
				return c.Call(ctx, "frappe.ping", map[string]any{"n": 1})
			},
			verb: "call", args: `{"method":"frappe.ping","kwargs":{"n":1}}`, want: "pong",
		},
		{
			name: "query", reply: `{"columns":["z","a"],"rows":[[9007199254740993,"x"]]}`,
			run:  func(c *Client) (any, error) { return c.Query(ctx, "select z, a from t", false) },
			verb: "query", args: `{"sql":"select z, a from t","write":false}`,
			want: Rows{Columns: []string{"z", "a"}, Rows: [][]any{{json.Number("9007199254740993"), "x"}}},
		},
		{
			name: "query with write", reply: `{"columns":[],"rows":[]}`,
			run:  func(c *Client) (any, error) { return c.Query(ctx, "update t set a = 1", true) },
			verb: "query", args: `{"sql":"update t set a = 1","write":true}`,
			want: Rows{Columns: []string{}, Rows: [][]any{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newCannedHelper(t)
			h.answer(t, tt.reply)
			got, err := tt.run(h.client)
			if err != nil {
				t.Fatalf("%s: %v (stderr %q)", tt.name, err, h.stderr)
			}
			if tt.want != nil && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("result = %#v, want %#v", got, tt.want)
			}
			verb, args := h.request(t)
			if verb != tt.verb || args != tt.args {
				t.Errorf("request = %s %s, want %s %s", verb, args, tt.verb, tt.args)
			}
			if got := h.stdout.String(); got != "printed by frappe\n" {
				t.Errorf("the helper's stdout went elsewhere: c.Stdout = %q", got)
			}
		})
	}
}

func TestExceptionsMapToCodes(t *testing.T) {
	tests := []struct {
		excType string
		code    string
		exit    int
		hint    string
	}{
		{"DoesNotExistError", errs.CodeNotFound, errs.ExitFailure, ""},
		{"PermissionError", errs.CodePermissionDenied, errs.ExitFailure, ""},
		{"TimestampMismatchError", errs.CodeSiteChanged, errs.ExitRefused, ""},
		{"WegReadOnlyError", errs.CodeReadOnly, errs.ExitRefused, "pass --write"},
		{"WegUsageError", errs.CodeUsage, errs.ExitUsage, ""},
		{"ValidationError", errs.CodeFrappeError, errs.ExitFailure, ""},
		{"NameError", errs.CodeFrappeError, errs.ExitFailure, ""},
	}
	for _, tt := range tests {
		t.Run(tt.excType, func(t *testing.T) {
			h := newCannedHelper(t)
			h.fail(t, tt.excType, "it went wrong")
			_, err := h.client.Get(context.Background(), "ToDo", "t1")
			var e *errs.Error
			if !errors.As(err, &e) {
				t.Fatalf("error = %v, want an *errs.Error", err)
			}
			if e.Code != tt.code || errs.ExitCode(err) != tt.exit || e.Hint != tt.hint {
				t.Errorf("code %q exit %d hint %q, want %q %d %q",
					e.Code, errs.ExitCode(err), e.Hint, tt.code, tt.exit, tt.hint)
			}
			want := "Frappe " + tt.excType + ": it went wrong"
			if e.Message != want || err.Error() != want {
				t.Errorf("message %q, Error() %q, want %q", e.Message, err.Error(), want)
			}
			var exc *Exception
			if !errors.As(err, &exc) || exc.Type != tt.excType {
				t.Errorf("the *Exception is not the cause: %v", err)
			}
			if tb := Traceback(err); tb != "Traceback: "+tt.excType {
				t.Errorf("traceback = %q", tb)
			}
		})
	}
}

func TestReplyWithoutErrorDetailIsAFrappeError(t *testing.T) {
	h := newCannedHelper(t)
	writeFile(t, h.replyPath, `{"ok":false,"channel":"fd3"}`+"\n", 0o600)
	err := h.client.Delete(context.Background(), "ToDo", "t1")
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeFrappeError {
		t.Fatalf("error = %v, want code %s", err, errs.CodeFrappeError)
	}
	if !strings.Contains(err.Error(), "WegHelperError") {
		t.Errorf("error = %q", err.Error())
	}
}

func TestUndecodableDataIsAFailure(t *testing.T) {
	h := newCannedHelper(t)
	h.answer(t, `"not a document"`)
	_, err := h.client.Get(context.Background(), "ToDo", "t1")
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeFailure {
		t.Fatalf("error = %v, want code %s", err, errs.CodeFailure)
	}
}

func TestRowsJSONKeepsColumnOrder(t *testing.T) {
	tests := []struct {
		name string
		rows Rows
		want string
	}{
		{
			"column order",
			Rows{
				Columns: []string{"z", "a", "m"},
				Rows:    [][]any{{1, "x", nil}, {json.Number("12345678901234567890"), "y", true}},
			},
			`[{"z":1,"a":"x","m":null},{"z":12345678901234567890,"a":"y","m":true}]`,
		},
		{"no rows", Rows{Columns: []string{"a"}}, `[]`},
		{"escaped names", Rows{Columns: []string{`a"b`}, Rows: [][]any{{1}}}, `[{"a\"b":1}]`},
		{"short row", Rows{Columns: []string{"a", "b"}, Rows: [][]any{{1}}}, `[{"a":1,"b":null}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.rows)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("json = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestDataVerbThroughTheRealHelper(t *testing.T) {
	f := newHelperFixture(t, "")
	doc, err := f.client.Get(context.Background(), "ToDo", "t1")
	if err != nil {
		t.Fatalf("get: %v (stderr %q)", err, f.stderr)
	}
	if doc["name"] != "t1" || doc["doctype"] != "ToDo" {
		t.Errorf("doc = %v", doc)
	}
	if f.stdout.Len() != 0 || !strings.Contains(f.stderr.String(), "loading ToDo t1") {
		t.Errorf("Frappe's print reached stdout %q, stderr %q", f.stdout, f.stderr)
	}
	_, err = f.client.Get(context.Background(), "ToDo", "missing")
	var e *errs.Error
	const want = "Frappe DoesNotExistError: ToDo missing not found"
	if !errors.As(err, &e) || e.Code != errs.CodeNotFound || err.Error() != want {
		t.Errorf("missing document: %v", err)
	}
}
