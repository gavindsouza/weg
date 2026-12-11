/*
Copyright © 2025 Gavin <me@gavv.in>

Where a record is filed: under its own module when it has one, else under
the module of the DocType it belongs to.
*/
package pull

import (
	"testing"

	"github.com/gavindsouza/weg/internal/run"
)

// placeExcludes keeps only Client Scripts.
const placeExcludes = "doctype,custom_field,property_setter,server_script,report," +
	"print_format,workflow,notification,workspace,letter_head"

// todoClientScript is a Client Script on ToDo, whose own module is module.
func todoClientScript(module string) map[string]any {
	return map[string]any{
		"doctype": "Client Script", "name": "Weg Hello", "dt": "ToDo", "module": module,
		"view": "Form", "enabled": 1, "script": "// hello",
		"owner": "bob@example.com", "creation": siteTime("08:00:00"),
		"modified": siteTime("08:00:00"), "modified_by": "bob@example.com", "docstatus": 0,
	}
}

// newPlaceScenario serves a site whose ToDo DocType is in the Desk module,
// with the Client Script on ToDo whose own module is module, and clones it.
func newPlaceScenario(t *testing.T, module string) *scenario {
	t.Helper()
	sc := newScenario(t)
	sc.site.users = map[string]string{"bob@example.com": "Bob"}
	sc.site.modules = []map[string]any{
		{"name": "Custom", "app_name": "frappe", "module_name": "Custom"},
		{"name": "Desk", "app_name": "frappe", "module_name": "Desk"},
	}
	sc.site.docs["DocType/ToDo"] = map[string]any{"name": "ToDo", "module": "Desk"}
	sc.site.docs["Client Script/Weg Hello"] = todoClientScript(module)
	err := Clone(t.Context(), []string{sc.site.srv.URL, sc.dir}, CloneOptions{
		APIKey: "key", APISecret: "secret", NonInteractive: true,
		Exclude: placeExcludes, Runner: run.Exec{}, Events: &recorder{},
	})
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	t.Logf("files at HEAD:\n%s", sc.git("ls-tree", "-r", "--name-only", "HEAD"))
	return sc
}

// The paths of the Client Script on ToDo: under its own module Custom, and
// under ToDo's module Desk.
const (
	helloOwnPath  = "custom/client_script/weg_hello.json"
	helloDeskPath = "desk/client_script/weg_hello.json"
)

// A Client Script on ToDo (a DocType of the Desk module) whose own module is
// Custom is filed under custom/, not under desk/.
func TestClientScriptFiledUnderItsOwnModule(t *testing.T) {
	sc := newPlaceScenario(t, "Custom")
	if sc.git("ls-tree", "--name-only", "HEAD", "--", helloOwnPath) == "" {
		t.Errorf("%s is not committed", helloOwnPath)
	}
	if out := sc.git("log", "--format=%h %s", "--", helloDeskPath); out != "" {
		t.Errorf("commits file the script under desk/:\n%s", out)
	}
}

// A Client Script with no module of its own is filed under its DocType's
// module, desk/. When the site gives it the module Custom, a pull confirms
// the move with the site's copy: the old file goes and the new one is
// written.
func TestClientScriptMovedToItsOwnModule(t *testing.T) {
	sc := newPlaceScenario(t, "")
	if sc.git("ls-tree", "--name-only", "HEAD", "--", helloDeskPath) == "" {
		t.Fatalf("%s is not committed for a script with no module", helloDeskPath)
	}
	sc.site.docs["Client Script/Weg Hello"] = todoClientScript("Custom")
	rec := &recorder{}
	if _, err := sc.pull(PullOptions{Events: rec}); err != nil {
		t.Fatalf("pull: %v", err)
	}
	t.Logf("files at HEAD after the pull:\n%s\nwarnings: %q", sc.git("ls-tree", "-r", "--name-only", "HEAD"),
		rec.texts(EventWarn))
	if sc.git("ls-tree", "--name-only", "HEAD", "--", helloDeskPath) != "" {
		t.Errorf("%s is still committed after the site moved the script", helloDeskPath)
	}
	if sc.git("ls-tree", "--name-only", "HEAD", "--", helloOwnPath) == "" {
		t.Errorf("%s is not committed after the site moved the script", helloOwnPath)
	}
	if s := "  - " + helloDeskPath + " (moved to " + helloOwnPath + ")"; !rec.has(EventStep, s) {
		t.Errorf("no removal line %q:\n%q", s, rec.texts(EventStep))
	}
}
