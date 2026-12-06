package doc

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/frappe/target"
	"github.com/gavindsouza/weg/internal/iostreams"
)

type fakeSite struct {
	target.Site
	doctype, name string
	query         frappe.ListQuery
	doc           map[string]any
	docs          []map[string]any
	err           error
	openErr       error
	calls         []string
	fields        map[string]any
}

func (f *fakeSite) Get(_ context.Context, doctype, name string) (map[string]any, error) {
	f.doctype, f.name = doctype, name
	return f.doc, f.err
}

func (f *fakeSite) List(_ context.Context, doctype string, q frappe.ListQuery) ([]map[string]any, error) {
	f.doctype, f.query = doctype, q
	return f.docs, f.err
}

func (f *fakeSite) Insert(_ context.Context, doctype string, doc map[string]any) (map[string]any, error) {
	f.calls, f.doctype, f.fields = append(f.calls, "insert"), doctype, doc
	return f.doc, f.err
}

func (f *fakeSite) Update(_ context.Context, doctype, name string, patch map[string]any) (map[string]any, error) {
	f.calls, f.doctype, f.name, f.fields = append(f.calls, "update"), doctype, name, patch
	return f.doc, f.err
}

func (f *fakeSite) Delete(_ context.Context, doctype, name string) error {
	f.calls, f.doctype, f.name = append(f.calls, "delete"), doctype, name
	return f.err
}

func testFactory() (*cmdutil.Factory, *bytes.Buffer, *bytes.Buffer, *bytes.Buffer) {
	ios, in, out, errOut := iostreams.Test()
	return &cmdutil.Factory{
		IOStreams: ios, Getenv: func(string) string { return "" },
		Chatter: func() cmdutil.Chatter { return cmdutil.Chatter{} },
	}, in, out, errOut
}

// runGroup runs the doc group with args against site, the opener faked.
func runGroup(t *testing.T, f *cmdutil.Factory, site *fakeSite, where target.Where, args ...string) error {
	t.Helper()
	open := func(context.Context, target.Options) (target.Site, target.Where, error) {
		return site, where, site.openErr
	}
	run := func(c *common) { c.open = open }
	cmd := NewCmdDoc(f)
	cmd.RemoveCommand(cmd.Commands()...)
	cmd.AddCommand(
		NewCmdGet(f, func(o *GetOptions) error { run(&o.common); return runGet(context.Background(), o) }),
		NewCmdList(f, func(o *ListOptions) error { run(&o.common); return runList(context.Background(), o) }),
		NewCmdNew(f, func(o *NewOptions) error { run(&o.common); return runNew(context.Background(), o) }),
		NewCmdSet(f, func(o *SetOptions) error { run(&o.common); return runSet(context.Background(), o) }),
		NewCmdDelete(f, func(o *DeleteOptions) error { run(&o.common); return runDelete(context.Background(), o) }),
	)
	cmd.SetArgs(args)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	return cmd.Execute()
}

var local = target.Where{Site: "s", Bench: "b"}

func TestGetTextEqualsJSON(t *testing.T) {
	site := &fakeSite{doc: map[string]any{"name": "x", "status": "Open"}}
	f, _, out, errOut := testFactory()
	if err := runGroup(t, f, site, local, "get", "ToDo", "x"); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	f, _, out, _ = testFactory()
	if err := runGroup(t, f, site, local, "get", "ToDo", "x", "--json"); err != nil {
		t.Fatal(err)
	}
	if text != out.String() || !strings.Contains(text, "  \"name\": \"x\"") {
		t.Errorf("text %q and json %q differ", text, out.String())
	}
	if site.doctype != "ToDo" || site.name != "x" || errOut.Len() != 0 {
		t.Errorf("request %q %q, stderr %q", site.doctype, site.name, errOut.String())
	}
}

func TestGetJQ(t *testing.T) {
	f, _, out, _ := testFactory()
	site := &fakeSite{doc: map[string]any{"status": "Open"}}
	if err := runGroup(t, f, site, local, "get", "ToDo", "x", "--jq", ".status"); err != nil {
		t.Fatal(err)
	}
	if out.String() != "Open\n" {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestGetArgs(t *testing.T) {
	f, _, _, _ := testFactory()
	if got := errs.ExitCode(runGroup(t, f, &fakeSite{}, local, "get", "ToDo")); got != errs.ExitUsage {
		t.Errorf("exit code = %d, want %d", got, errs.ExitUsage)
	}
}

func TestRemoteNote(t *testing.T) {
	where := target.Where{Remote: true, URL: "http://h"}
	f, _, _, errOut := testFactory()
	if err := runGroup(t, f, &fakeSite{}, where, "get", "ToDo", "x"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut.String(), "Using http://h (from --url)") {
		t.Errorf("stderr = %q", errOut.String())
	}
	f, _, _, errOut = testFactory()
	f.Chatter = func() cmdutil.Chatter { return cmdutil.Chatter{Quiet: true} }
	if err := runGroup(t, f, &fakeSite{}, where, "get", "ToDo", "x"); err != nil {
		t.Fatal(err)
	}
	if errOut.Len() != 0 {
		t.Errorf("quiet stderr = %q", errOut.String())
	}
}

func TestDebugTraceback(t *testing.T) {
	err := &frappe.Exception{Type: "DoesNotExistError", Message: "gone", Traceback: "Traceback (x)"}
	for _, debug := range []bool{false, true} {
		f, _, out, errOut := testFactory()
		args := []string{"get", "ToDo", "x"}
		if debug {
			args = append(args, "--debug")
		}
		got := runGroup(t, f, &fakeSite{err: err}, local, args...)
		if !errors.Is(got, err) && got == nil {
			t.Fatal("no error")
		}
		if out.Len() != 0 || strings.Contains(errOut.String(), "Traceback") != debug {
			t.Errorf("debug=%v stdout %q stderr %q", debug, out.String(), errOut.String())
		}
	}
}

func TestListQueryAndText(t *testing.T) {
	site := &fakeSite{docs: []map[string]any{
		{"name": "a", "status": "Open", "n": 1.0, "x": nil},
		{"name": "b", "status": "Closed\tx", "n": 2.0},
	}}
	f, _, out, _ := testFactory()
	err := runGroup(t, f, site, local, "list", "ToDo", "--filters", `{"status":"Open"}`,
		"--fields", "name, status,n,x", "--limit", "5", "--order-by", "modified desc")
	if err != nil {
		t.Fatal(err)
	}
	want := frappe.ListQuery{
		Filters: map[string]any{"status": "Open"}, Fields: []string{"name", "status", "n", "x"},
		Limit: 5, OrderBy: "modified desc",
	}
	if !reflect.DeepEqual(site.query, want) || site.doctype != "ToDo" {
		t.Errorf("query = %+v, want %+v", site.query, want)
	}
	wantOut := "name\tstatus\tn\tx\na\tOpen\t1\t\nb\tClosed x\t2\t\n"
	if out.String() != wantOut {
		t.Errorf("stdout = %q, want %q", out.String(), wantOut)
	}
}

func TestListNamesOnly(t *testing.T) {
	site := &fakeSite{docs: []map[string]any{{"name": "a"}, {"name": "b"}}}
	f, _, out, _ := testFactory()
	if err := runGroup(t, f, site, local, "list", "ToDo"); err != nil {
		t.Fatal(err)
	}
	if out.String() != "a\nb\n" {
		t.Errorf("stdout = %q", out.String())
	}
	if site.query.Limit != 20 || !reflect.DeepEqual(site.query.Fields, []string{"name"}) || site.query.Filters != nil {
		t.Errorf("default query = %+v", site.query)
	}
}

func TestListJSON(t *testing.T) {
	f, _, out, _ := testFactory()
	if err := runGroup(t, f, &fakeSite{}, local, "list", "ToDo", "--json"); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != "[]" {
		t.Errorf("empty list = %q", out.String())
	}
	f, _, out, _ = testFactory()
	site := &fakeSite{docs: []map[string]any{{"name": "a"}}}
	if err := runGroup(t, f, site, local, "list", "ToDo", "--json", "--jq", ".[0].name"); err != nil {
		t.Fatal(err)
	}
	if out.String() != "a\n" {
		t.Errorf("jq = %q", out.String())
	}
}

func TestListFiltersFromStdin(t *testing.T) {
	site := &fakeSite{}
	f, in, _, _ := testFactory()
	in.WriteString(`{"owner":"me"}`)
	if err := runGroup(t, f, site, local, "list", "ToDo", "--filters", "-"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(site.query.Filters, map[string]any{"owner": "me"}) {
		t.Errorf("filters = %v", site.query.Filters)
	}
}

func TestListUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"list", "ToDo", "--filters", "[1]"},
		{"list", "ToDo", "--filters", "{"},
		{"list", "ToDo", "--limit", "-1"},
		{"list", "ToDo", "--fields", ","},
		{"list"},
	} {
		f, _, out, _ := testFactory()
		if got := errs.ExitCode(runGroup(t, f, &fakeSite{}, local, args...)); got != errs.ExitUsage || out.Len() != 0 {
			t.Errorf("%v: exit %d, stdout %q", args, got, out.String())
		}
	}
}

func TestListFlags(t *testing.T) {
	f, _, _, _ := testFactory()
	var got *ListOptions
	cmd := NewCmdList(f, func(o *ListOptions) error { got = o; return nil })
	cmd.SetArgs([]string{"ToDo", "--site", "s", "--url", "u", "--user", "bob", "--debug", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got.Doctype != "ToDo" || got.Flags.Site != "s" || got.Flags.URL != "u" || got.Flags.User != "bob" ||
		!got.Flags.Debug || !got.Output.JSON || got.Limit != 20 || got.Fields != "name" {
		t.Errorf("options wrong: %+v", got)
	}
}

func TestOpenFailure(t *testing.T) {
	f, _, out, _ := testFactory()
	want := errs.Usage(errs.CodeUsage, "no project")
	err := runGroup(t, f, &fakeSite{openErr: want}, local, "get", "ToDo", "x")
	if !errors.Is(err, want) || out.Len() != 0 {
		t.Errorf("err = %v, stdout %q", err, out.String())
	}
}
