/*
Copyright © 2025 Gavin <me@gavv.in>

[scope] modules in .weg/site.toml: the modules a clone and its pulls fetch
and export. An empty scope is every module.
*/
package pull

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// scopeExcludes keeps the entity types the scope scenarios hold: Server
// Scripts and Client Scripts.
const scopeExcludes = "doctype,custom_field,property_setter,report,print_format,workflow,notification," +
	"workspace,letter_head"

// The scope scenario's export paths: a Server Script and a Client Script
// in Custom (the script by its own module, the Client Script by its
// DocType's), and the same in Selling.
const (
	calcScopePath  = "custom/server_script/calc.json"
	noteScopePath  = "custom/client_script/note_hint.json"
	priceScopePath = "selling/server_script/price.json"
	orderScopePath = "selling/client_script/order_hint.json"
)

// scopeScript is a Server Script of the scope scenario in module.
func scopeScript(name, module, script string) map[string]any {
	return map[string]any{
		"doctype": "Server Script", "name": name, "module": module, "script_type": "API",
		"api_method": strings.ToLower(name), "script": script,
		"owner": "alice@example.com", "creation": siteTime("08:00:00"),
		"modified": siteTime("09:00:00"), "modified_by": "bob@example.com", "docstatus": 0,
	}
}

// scopeClientScript is a Client Script of the scope scenario on dt, with no
// module of its own: it is filed under dt's module.
func scopeClientScript(name, dt, script string) map[string]any {
	return map[string]any{
		"doctype": "Client Script", "name": name, "dt": dt, "module": "", "view": "Form",
		"enabled": 1, "script": script,
		"owner": "alice@example.com", "creation": siteTime("08:00:00"),
		"modified": siteTime("09:00:00"), "modified_by": "bob@example.com", "docstatus": 0,
	}
}

// newScopeScenario serves a site with the modules Custom and Selling, a
// Server Script and a Client Script in each, and a Version of each by Bob.
func newScopeScenario(t *testing.T) *scenario {
	t.Helper()
	sc := newScenario(t)
	s := sc.site
	s.users = map[string]string{"alice@example.com": "Alice", "bob@example.com": "Bob", "carol@example.com": "Carol"}
	s.modules = []map[string]any{
		{"name": "Custom", "app_name": "frappe", "module_name": "Custom"},
		{"name": "Selling", "app_name": "erpnext", "module_name": "Selling"},
	}
	s.docs["DocType/Note"] = map[string]any{"name": "Note", "module": "Custom"}
	s.docs["DocType/Sales Order"] = map[string]any{"name": "Sales Order", "module": "Selling"}
	s.docs["Server Script/Calc"] = scopeScript("Calc", "Custom", "x = 2")
	s.docs["Server Script/Price"] = scopeScript("Price", "Selling", "p = 2")
	s.docs["Client Script/Note Hint"] = scopeClientScript("Note Hint", "Note", "note(2)")
	s.docs["Client Script/Order Hint"] = scopeClientScript("Order Hint", "Sales Order", "order(2)")
	edit := func(name, doctype, docname, from, to string) {
		s.versions = append(s.versions, kindsVersion(t, name, doctype, docname, "bob@example.com", "09:00:00",
			saved([]any{"script", from, to})))
	}
	edit("v-calc", "Server Script", "Calc", "x = 1", "x = 2")
	edit("v-price", "Server Script", "Price", "p = 1", "p = 2")
	edit("v-note", "Client Script", "Note Hint", "note(1)", "note(2)")
	edit("v-order", "Client Script", "Order Hint", "order(1)", "order(2)")
	return sc
}

// cloneScope clones the scenario site with the scope modules.
func cloneScope(t *testing.T, sc *scenario, modules string) error {
	t.Helper()
	return Clone(t.Context(), []string{sc.site.srv.URL, sc.dir}, CloneOptions{
		APIKey: "key", APISecret: "secret", NonInteractive: true, Modules: modules,
		Exclude: scopeExcludes, Runner: run.Exec{}, Events: &recorder{},
	})
}

// getDocs returns the documents the site was asked for by name, as
// "<doctype>/<name>".
func getDocs(sc *scenario) []string {
	var docs []string
	for _, r := range sc.site.requests() {
		rest, ok := strings.CutPrefix(r, "GET /api/resource/")
		if !ok {
			continue
		}
		path, _, _ := strings.Cut(rest, "?")
		if strings.Contains(path, "/") {
			docs = append(docs, path)
		}
	}
	return docs
}

// headFiles lists the files at HEAD.
func headFiles(sc *scenario) []string {
	return strings.Split(sc.git("ls-tree", "-r", "--name-only", "HEAD"), "\n")
}

// A clone with the scope Custom reads only Custom's documents in full and
// exports only them: the Selling Server Script and the Client Script on a
// Selling DocType are never asked for by name, and no commit touches a
// Selling path. The scope is saved in site.toml.
func TestScopeFiltersFetchAndExport(t *testing.T) {
	sc := newScopeScenario(t)
	if err := cloneScope(t, sc, "Custom"); err != nil {
		t.Fatalf("clone: %v", err)
	}
	docs := getDocs(sc)
	t.Logf("documents read by name:\n%s", strings.Join(docs, "\n"))
	t.Logf("files at HEAD:\n%s", strings.Join(headFiles(sc), "\n"))
	for _, doc := range []string{"Server Script/Price", "Client Script/Order Hint"} {
		if slices.Contains(docs, doc) {
			t.Errorf("the clone read %s, which is outside the scope", doc)
		}
	}
	for _, doc := range []string{"Server Script/Calc", "Client Script/Note Hint"} {
		if !slices.Contains(docs, doc) {
			t.Errorf("the clone did not read %s", doc)
		}
	}
	for _, p := range []string{calcScopePath, noteScopePath} {
		if !slices.Contains(headFiles(sc), p) {
			t.Errorf("%s is not committed", p)
		}
	}
	if out := sc.git("log", "--all", "--format=%h %an %s", "--", "selling"); out != "" {
		t.Errorf("commits touch selling/:\n%s", out)
	}
	if toml := sc.read(".weg/site.toml"); !strings.Contains(toml, "[scope]\n  modules = [\"Custom\"]") {
		t.Errorf("site.toml has no [scope] modules = [\"Custom\"]:\n%s", toml)
	}
}

// scopeWarning is the warning a pull gives for the files outside the scope.
const scopeWarning = "outside [scope] modules, so no longer updated; remove them with git rm if you no longer want them"

// setScope writes modules as the scope in the export's site.toml and, when
// commit is set, commits it.
func setScope(t *testing.T, sc *scenario, modules string, commit bool) {
	t.Helper()
	toml := sc.read(".weg/site.toml")
	const empty = "[scope]\n  modules = []\n"
	if !strings.Contains(toml, empty) {
		t.Fatalf("site.toml has no empty scope:\n%s", toml)
	}
	sc.write(".weg/site.toml", strings.Replace(toml, empty, "[scope]\n  modules = "+modules+"\n", 1))
	if commit {
		sc.git("add", ".weg/site.toml")
		sc.git("commit", "-q", "-m", "chore: scope "+modules)
	}
}

// A clone whose scope names a module the site does not have stops before
// it creates anything, with exit 2. A pull whose site.toml names one
// refuses, with exit 3, and changes nothing.
func TestScopeUnknownModule(t *testing.T) {
	sc := newScopeScenario(t)
	cloneErr := cloneScope(t, sc, "Custom,Nope")
	t.Logf("clone: %v", cloneErr)
	ce, ok := errors.AsType[*errs.Error](cloneErr)
	if !ok || ce.Code != errs.CodeUnknownModule || errs.ExitCode(cloneErr) != errs.ExitUsage {
		t.Fatalf("clone error = %v, want a usage error (exit 2) with code %s", cloneErr, errs.CodeUnknownModule)
	}
	if want := `no module named "Nope" on ` + sc.site.srv.URL + "; the site has: Custom, Selling"; ce.Message != want {
		t.Errorf("message = %q, want %q", ce.Message, want)
	}
	if _, err := os.Stat(sc.dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the clone left %s behind (%v)", sc.dir, err)
	}

	if err := cloneScope(t, sc, ""); err != nil {
		t.Fatalf("clone: %v", err)
	}
	setScope(t, sc, `["Nope"]`, false)
	before := sc.fullSnapshot("before the pull")
	_, err := sc.pull(PullOptions{})
	t.Logf("pull: %v", err)
	if ce := requireRefused(t, err, errs.CodeUnknownModule); !strings.HasPrefix(ce.Message, `no module named "Nope"`) {
		t.Errorf("message = %q", ce.Message)
	}
	requireSameState(t, before, sc.fullSnapshot("after the pull"))
}

// Narrowing the scope of an export to Custom leaves the Selling files as
// they are: an edit of a Selling document on the site does not reach them,
// a Selling document deleted on the site does not remove its file, and the
// site is not asked about them. One warning lists them. Custom documents
// are pulled as before. A snapshot pull (--no-history) does the same.
func TestScopeNarrowedKeepsFiles(t *testing.T) {
	for _, mode := range []string{"history", "snapshot"} {
		t.Run(mode, func(t *testing.T) { scopeNarrowed(t, mode == "snapshot") })
	}
}

func scopeNarrowed(t *testing.T, snapshot bool) {
	t.Helper()
	sc := newScopeScenario(t)
	if err := cloneScope(t, sc, ""); err != nil {
		t.Fatalf("clone: %v", err)
	}
	price, order := sc.read(priceScopePath), sc.read(orderScopePath)
	setScope(t, sc, `["Custom"]`, true)
	start := sc.git("rev-parse", "HEAD")

	s := sc.site
	s.docs["Server Script/Calc"] = scopeScript("Calc", "Custom", "x = 3")
	s.docs["Server Script/Price"] = scopeScript("Price", "Selling", "p = 3")
	s.versions = append(s.versions,
		kindsVersion(t, "v-calc-3", "Server Script", "Calc", "carol@example.com", "10:00:00",
			saved([]any{"script", "x = 2", "x = 3"})),
		kindsVersion(t, "v-price-3", "Server Script", "Price", "carol@example.com", "10:10:00",
			saved([]any{"script", "p = 2", "p = 3"})))
	s.deleted = append(s.deleted, startDeletion(t, "DEL-1", "carol@example.com", "10:20:00",
		s.docs["Client Script/Order Hint"]))
	delete(s.docs, "Client Script/Order Hint")
	asked := len(s.requests())

	rec := &recorder{}
	if _, err := sc.pull(PullOptions{Events: rec, NoHistory: snapshot}); err != nil {
		t.Fatalf("pull: %v", err)
	}
	t.Logf("warnings: %q", rec.texts(EventWarn))
	t.Logf("commits since the scope change:\n%s", sc.git("log", "--format=%an %s", "--name-status", start+"..HEAD"))
	if got := sc.read(priceScopePath); got != price {
		t.Errorf("%s changed:\n%s\nwant:\n%s", priceScopePath, got, price)
	}
	if got := sc.read(orderScopePath); got != order {
		t.Errorf("%s changed:\n%s\nwant:\n%s", orderScopePath, got, order)
	}
	if out := sc.git("log", "--format=%h %an %s", start+"..HEAD", "--", "selling"); out != "" {
		t.Errorf("commits touch selling/:\n%s", out)
	}
	if got := sc.readDoc(calcScopePath)["script"]; got != "x = 3" {
		t.Errorf("%s did not get the site's edit: script = %q", calcScopePath, got)
	}
	var warned []string
	for _, w := range rec.texts(EventWarn) {
		if strings.Contains(w, scopeWarning) {
			warned = append(warned, w)
		}
	}
	if len(warned) != 1 || !strings.Contains(warned[0], orderScopePath) || !strings.Contains(warned[0], priceScopePath) {
		t.Errorf("warnings naming the scope = %q, want one listing %s and %s", warned, orderScopePath, priceScopePath)
	}
	for _, r := range s.requests()[asked:] {
		if strings.Contains(r, "/Price") || strings.Contains(r, "/Order Hint") {
			t.Errorf("the pull asked the site about a document outside the scope: %s", r)
		}
	}
}

// narrowScope clones the scope scenario with every module, then narrows
// the scope to Custom in a commit.
func narrowScope(t *testing.T) *scenario {
	t.Helper()
	sc := newScopeScenario(t)
	if err := cloneScope(t, sc, ""); err != nil {
		t.Fatalf("clone: %v", err)
	}
	setScope(t, sc, `["Custom"]`, true)
	return sc
}

// A pull after the scope narrowed to Custom keeps Selling in modules.txt,
// as it keeps Selling's files: the pull lists the modules it fetched, and
// those outside the scope come from modules.txt at the site branch's
// start.
func TestScopeNarrowedKeepsModulesOutside(t *testing.T) {
	for _, snapshot := range []bool{false, true} {
		t.Run(map[bool]string{false: "history", true: "snapshot"}[snapshot], func(t *testing.T) {
			sc := narrowScope(t)
			const all = "Custom\nSelling\n"
			if got := sc.read("modules.txt"); got != all {
				t.Fatalf("modules.txt after the clone = %q, want %q", got, all)
			}
			if _, err := sc.pull(PullOptions{NoHistory: snapshot}); err != nil {
				t.Fatalf("pull: %v", err)
			}
			if got := sc.read("modules.txt"); got != all {
				t.Errorf("modules.txt after the pull = %q, want %q", got, all)
			}
			if got := sc.git("show", siteBranch+":modules.txt") + "\n"; got != all {
				t.Errorf("modules.txt on %s = %q, want %q", siteBranch, got, all)
			}
		})
	}
}

// The files outside a narrowed scope are named in a warning on the first
// pull after the narrowing only: the site branch's start then holds the
// narrowed site.toml, so the next pull keeps them without a word.
func TestScopeNarrowedWarnsOnce(t *testing.T) {
	for _, snapshot := range []bool{false, true} {
		t.Run(map[bool]string{false: "history", true: "snapshot"}[snapshot], func(t *testing.T) {
			sc := narrowScope(t)
			warnings := func(which string) int {
				t.Helper()
				rec := &recorder{}
				if _, err := sc.pull(PullOptions{Events: rec, NoHistory: snapshot}); err != nil {
					t.Fatalf("%s pull: %v", which, err)
				}
				n := 0
				for _, w := range rec.texts(EventWarn) {
					if strings.Contains(w, scopeWarning) {
						n++
					}
				}
				return n
			}
			if n := warnings("first"); n != 1 {
				t.Errorf("the first pull after narrowing gave %d scope warnings, want 1", n)
			}
			if n := warnings("second"); n != 0 {
				t.Errorf("the second pull after narrowing gave %d scope warnings, want none", n)
			}
		})
	}
}

// Widening the scope to Selling brings its documents in as the site has
// them now: one created before the window lands in the reconcile commit,
// with none of its earlier history, and one created inside the window has
// its create commit and its edit.
func TestScopeWidenedBringsModuleIn(t *testing.T) {
	const freshPath = "selling/server_script/fresh.json"
	sc := newScopeScenario(t)
	if err := cloneScope(t, sc, "Custom"); err != nil {
		t.Fatalf("clone: %v", err)
	}
	toml := sc.read(".weg/site.toml")
	sc.write(".weg/site.toml", strings.Replace(toml, `modules = ["Custom"]`, `modules = ["Custom", "Selling"]`, 1))
	sc.git("add", ".weg/site.toml")
	sc.git("commit", "-q", "-m", "chore: scope Custom and Selling")
	start := sc.git("rev-parse", "HEAD")

	s := sc.site
	fresh := scopeScript("Fresh", "Selling", "f = 2")
	fresh["owner"], fresh["creation"] = "carol@example.com", siteTime("10:00:00")
	fresh["modified"] = siteTime("10:30:00")
	s.docs["Server Script/Fresh"] = fresh
	s.versions = append(s.versions, kindsVersion(t, "v-fresh", "Server Script", "Fresh", "bob@example.com",
		"10:30:00", saved([]any{"script", "f = 1", "f = 2"})))

	if _, err := sc.pull(PullOptions{}); err != nil {
		t.Fatalf("pull: %v", err)
	}
	t.Logf("commits since the scope change:\n%s", sc.git("log", "--format=%an %s", "--name-status", start+"..HEAD"))
	for path, key := range map[string]string{
		priceScopePath: "Server Script/Price", orderScopePath: "Client Script/Order Hint",
	} {
		if got, want := marshalExport(t, sc.readDoc(path)), exportedJSON(t, path, s.docs[key]); got != want {
			t.Errorf("%s =\n%s\nwant the site's current state:\n%s", path, got, want)
		}
		args := append([]string{"log", "--no-merges", "--format=%an %s", start + "..HEAD", "--"}, docFiles(path)...)
		if got := sc.git(args...); got != "Weg "+
			strings.SplitN(reconcileMessage(sc.site.srv.URL), "\n", 2)[0] {
			t.Errorf("commits of %s:\n%s\nwant only the reconcile commit", path, got)
		}
	}
	requireLog(t, sc, freshPath, "Carol "+gitTime("10:00:00")+" A", "Bob "+gitTime("10:30:00")+" M")
}
