package services

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
	svc "github.com/gavindsouza/weg/internal/services"
)

func TestStatusJSON(t *testing.T) {
	dir := newBench(t)
	f, out, errOut := testFactory()
	f.Runner = &run.Fake{}
	if err := execute(t, NewCmdStatus(f, nil), "--json"); err != nil {
		t.Fatal(err)
	}
	if errOut.String() != "" {
		t.Errorf("stderr = %q", errOut)
	}
	var res StatusResult
	if err := json.Unmarshal([]byte(out.String()), &res); err != nil {
		t.Fatalf("stdout %q: %v", out, err)
	}
	want := StatusResult{
		Context: "bench", Path: dir, BenchDir: dir, Frappe: "15", DefaultSite: "b.localhost",
		Apps:     []AppStatus{{"erpnext", "version-15", false}, {"frappe", "version-15", true}},
		Sites:    []SiteStatus{{"a.localhost", false, true}, {"b.localhost", true, false}},
		Services: ServiceStatus{Processes: []svc.Proc{}},
	}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("status = %+v\nwant %+v", res, want)
	}
}

func TestStatusListsAreNeverNull(t *testing.T) {
	dir := newBench(t)
	writeFiles(t, dir, map[string]string{"weg.toml": "[frappe]\nversion = \"16\"\n"})
	f, out, _ := testFactory()
	f.Runner = &run.Fake{}
	if err := execute(t, NewCmdStatus(f, nil), "--json"); err != nil {
		t.Fatal(err)
	}
	for _, null := range []string{`"apps": null`, `"sites": null`, `"processes": null`} {
		if strings.Contains(out.String(), null) {
			t.Errorf("stdout has %s:\n%s", null, out)
		}
	}
}

func TestStatusText(t *testing.T) {
	newBench(t)
	f, out, _ := testFactory()
	f.Runner = &run.Fake{}
	if err := execute(t, NewCmdStatus(f, nil)); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"Default site:  b.localhost", "a.localhost", "b.localhost  default, missing",
		"erpnext  version-15  missing", "Services:  not running",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if strings.HasPrefix(text, "{") {
		t.Errorf("text status is JSON:\n%s", text)
	}
}

func TestStatusJQ(t *testing.T) {
	newBench(t)
	f, out, _ := testFactory()
	f.Runner = &run.Fake{}
	if err := execute(t, NewCmdStatus(f, nil), "--jq", ".sites[].name"); err != nil {
		t.Fatal(err)
	}
	if out.String() != "a.localhost\nb.localhost\n" {
		t.Errorf("stdout = %q", out)
	}
}

func TestStatusJSONErrorGoesToStderr(t *testing.T) {
	t.Chdir(t.TempDir())
	f, out, errOut := testFactory()
	f.Runner = &run.Fake{}
	cmd := NewCmdStatus(f, nil)
	err := execute(t, cmd, "--json")
	wantExit(t, err, errs.ExitUsage)
	if out.String() != "" {
		t.Errorf("stdout = %q, want nothing", out)
	}
	var p errs.Payload
	if jerr := json.Unmarshal([]byte(errOut.String()), &p); jerr != nil || p.Code != errs.CodeNoProject {
		t.Errorf("stderr %q (%v): want a JSON error with code %s", errOut, jerr, errs.CodeNoProject)
	}
	if !cmd.SilenceErrors {
		t.Error("the error would print a second time as text")
	}
}

func TestStatusJSONInTheAppLayout(t *testing.T) {
	dir := newBench(t)
	if err := os.Remove(filepath.Join(dir, "weg.toml")); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{
		"pyproject.toml": "[project]\nname = \"my-app\"\n\n[tool.weg.frappe]\nversion = \"16\"\n\n" +
			"[[tool.weg.sites]]\nname = \"a.localhost\"\napps = [\"my_app\"]\n",
		".weg/bench/apps/frappe/frappe/__init__.py":     "",
		".weg/bench/sites/a.localhost/site_config.json": "{}",
	})
	f, out, _ := testFactory()
	f.Runner = &run.Fake{}
	if err := execute(t, NewCmdStatus(f, nil), "--json"); err != nil {
		t.Fatal(err)
	}
	var res StatusResult
	if err := json.Unmarshal([]byte(out.String()), &res); err != nil {
		t.Fatalf("stdout %q: %v", out, err)
	}
	bench := filepath.Join(dir, ".weg", "bench")
	want := StatusResult{
		Context: "app", Path: dir, BenchDir: bench, Frappe: "16", DefaultSite: "a.localhost",
		Apps:     []AppStatus{{"my_app", "", false}},
		Sites:    []SiteStatus{{"a.localhost", true, true}},
		Services: ServiceStatus{Processes: []svc.Proc{}},
	}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("status = %+v\nwant %+v", res, want)
	}
}
