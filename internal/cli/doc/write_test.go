package doc

import (
	"reflect"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/frappe/target"
)

func TestNewMergesDataAndPairs(t *testing.T) {
	site := &fakeSite{doc: map[string]any{"name": "t1", "status": "Open"}}
	f, in, out, errOut := testFactory()
	in.WriteString(`{"status":"Open","priority":"Low"}`)
	err := runGroup(t, f, site, local, "new", "ToDo", "--data", "-", "priority=High", "n=3", "description=hi there")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"status": "Open", "priority": "High", "n": 3.0, "description": "hi there"}
	if !reflect.DeepEqual(site.fields, want) || site.doctype != "ToDo" {
		t.Errorf("fields = %v on %q, want %v", site.fields, site.doctype, want)
	}
	if out.String() != "t1\n" || errOut.Len() != 0 {
		t.Errorf("stdout %q stderr %q", out.String(), errOut.String())
	}
}

func TestNewJSONIsWholeDocument(t *testing.T) {
	site := &fakeSite{doc: map[string]any{"name": "t1", "status": "Open"}}
	f, _, out, _ := testFactory()
	if err := runGroup(t, f, site, local, "new", "ToDo", "--json", "--jq", ".status"); err != nil {
		t.Fatal(err)
	}
	if out.String() != "Open\n" {
		t.Errorf("stdout = %q", out.String())
	}
	f, _, out, _ = testFactory()
	if err := runGroup(t, f, site, local, "new", "ToDo", "--json"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"name": "t1"`) || !strings.Contains(out.String(), `"status": "Open"`) {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestSetUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"set", "ToDo"},
		{"set", "ToDo", "x"},
		{"set", "ToDo", "x", "novalue"},
		{"set", "ToDo", "x", "--data", "[1]"},
		{"new"},
		{"new", "ToDo", "--data", "{"},
	} {
		f, _, out, _ := testFactory()
		site := &fakeSite{}
		if got := errs.ExitCode(runGroup(t, f, site, local, args...)); got != errs.ExitUsage {
			t.Errorf("%v: exit code = %d, want %d", args, got, errs.ExitUsage)
		}
		if out.Len() != 0 || len(site.calls) != 0 {
			t.Errorf("%v: stdout %q calls %v", args, out.String(), site.calls)
		}
	}
}

func TestSetSendsPatchAndPrintsName(t *testing.T) {
	site := &fakeSite{doc: map[string]any{"name": "x", "status": "Closed"}}
	f, _, out, _ := testFactory()
	err := runGroup(t, f, site, local, "set", "ToDo", "x", "status=Closed", "modified=2024-01-01 00:00:00")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"status": "Closed", "modified": "2024-01-01 00:00:00"}
	if !reflect.DeepEqual(site.fields, want) || site.name != "x" || out.String() != "x\n" {
		t.Errorf("patch %v name %q stdout %q", site.fields, site.name, out.String())
	}
	f, _, out, _ = testFactory()
	if err := runGroup(t, f, site, local, "set", "ToDo", "x", "status=Closed", "--json"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"status": "Closed"`) {
		t.Errorf("json = %q", out.String())
	}
}

func TestDeleteRefusesWithoutTerminalOrFlag(t *testing.T) {
	site := &fakeSite{openErr: errs.Failure(errs.CodeFailure, "target opened", nil)}
	f, _, out, errOut := testFactory()
	err := runGroup(t, f, site, local, "delete", "ToDo", "x")
	if got := errs.ExitCode(err); got != errs.ExitRefused {
		t.Fatalf("exit code = %d (%v), want %d", got, err, errs.ExitRefused)
	}
	if !strings.Contains(err.Error(), "--allow-delete") || out.Len() != 0 || errOut.Len() != 0 {
		t.Errorf("error %q stdout %q stderr %q", err, out.String(), errOut.String())
	}
	if len(site.calls) != 0 {
		t.Errorf("calls = %v", site.calls)
	}
}

func TestDeleteWithFlag(t *testing.T) {
	site := &fakeSite{}
	f, _, out, errOut := testFactory()
	if err := runGroup(t, f, site, local, "delete", "ToDo", "x", "--allow-delete"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(site.calls, []string{"delete"}) || site.doctype != "ToDo" || site.name != "x" {
		t.Errorf("calls %v on %q %q", site.calls, site.doctype, site.name)
	}
	if out.Len() != 0 || errOut.String() != "Deleted ToDo x\n" {
		t.Errorf("stdout %q stderr %q", out.String(), errOut.String())
	}
	f, _, _, errOut = testFactory()
	f.Chatter = quiet
	err := runGroup(t, f, &fakeSite{}, local, "delete", "ToDo", "x", "--allow-delete")
	if err != nil || errOut.Len() != 0 {
		t.Errorf("quiet: %v, stderr %q", err, errOut.String())
	}
}

func TestDeleteJSON(t *testing.T) {
	f, _, out, errOut := testFactory()
	if err := runGroup(t, f, &fakeSite{}, local, "delete", "ToDo", "x", "--allow-delete", "--json"); err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"doctype\": \"ToDo\",\n  \"name\": \"x\",\n  \"deleted\": true\n}\n"
	if out.String() != want || errOut.Len() != 0 {
		t.Errorf("stdout %q stderr %q", out.String(), errOut.String())
	}
}

func TestDeletePrompt(t *testing.T) {
	for _, tc := range []struct {
		answer  string
		deleted bool
	}{{"y\n", true}, {"n\n", false}, {"\n", false}} {
		site := &fakeSite{}
		f, in, out, errOut := testFactory()
		f.IOStreams.SetStdinTTY(true)
		f.IOStreams.SetStdoutTTY(true)
		in.WriteString(tc.answer)
		where := target.Where{Remote: true, URL: "http://h"}
		err := runGroup(t, f, site, where, "delete", "ToDo", "x")
		if tc.deleted {
			if err != nil || !reflect.DeepEqual(site.calls, []string{"delete"}) {
				t.Errorf("%q: err %v calls %v", tc.answer, err, site.calls)
			}
		} else if errs.ExitCode(err) != errs.ExitRefused || len(site.calls) != 0 {
			t.Errorf("%q: err %v calls %v", tc.answer, err, site.calls)
		}
		if !strings.Contains(errOut.String(), "Delete ToDo x on http://h (from --url)? [y/N]") || out.Len() != 0 {
			t.Errorf("%q: stderr %q stdout %q", tc.answer, errOut.String(), out.String())
		}
	}
}

func quiet() cmdutil.Chatter { return cmdutil.Chatter{Quiet: true} }
