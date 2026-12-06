package push

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/remote/site/sitetest"
	"github.com/gavindsouza/weg/internal/run"
)

// push runs a push of the export with opts.
func (sc *scenario) push(opts Options) (*Result, error) {
	sc.t.Helper()
	opts.Dir, opts.Runner, opts.Events = sc.dir, run.Exec{}, sc.events
	return Push(sc.t.Context(), opts)
}

// mustPush runs a push and fails the test on an error.
func (sc *scenario) mustPush(opts Options) *Result {
	sc.t.Helper()
	res, err := sc.push(opts)
	if err != nil {
		sc.t.Fatalf("Push: %v", err)
	}
	return res
}

// sent returns the document writes the site received past baseWrites, as
// "<method> <doctype>/<name>".
func (sc *scenario) sent() []string {
	var out []string
	for _, r := range sc.site.Writes()[sc.baseWrites:] {
		doc, ok := strings.CutPrefix(r.Path, "/api/resource/")
		if !ok {
			continue
		}
		if r.Method == http.MethodPost {
			name, _ := r.Body["name"].(string)
			doc += "/" + name
		}
		out = append(out, r.Method+" "+doc)
	}
	return out
}

// puts returns the bodies of the updates the site received past
// baseWrites, by "<doctype>/<name>".
func (sc *scenario) puts() map[string][]map[string]any {
	out := map[string][]map[string]any{}
	for _, r := range sc.site.Writes()[sc.baseWrites:] {
		if doc, ok := strings.CutPrefix(r.Path, "/api/resource/"); ok && r.Method == http.MethodPut {
			out[doc] = append(out[doc], r.Body)
		}
	}
	return out
}

// onlyPut returns the one update body of doc, failing the test unless the
// site received exactly one.
func (sc *scenario) onlyPut(doc string) map[string]any {
	sc.t.Helper()
	bodies := sc.puts()[doc]
	if len(bodies) != 1 {
		sc.t.Fatalf("the site received %d updates of %s, want 1; writes %q", len(bodies), doc, sc.sent())
	}
	return bodies[0]
}

// readJSON decodes the export file p at rev, or on disk when rev is "".
func (sc *scenario) readJSON(rev, p string) map[string]any {
	sc.t.Helper()
	var data []byte
	if rev == "" {
		var err error
		if data, err = os.ReadFile(filepath.Join(sc.dir, p)); err != nil {
			sc.t.Fatal(err)
		}
	} else {
		data = []byte(sc.git("show", rev+":"+p))
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		sc.t.Fatalf("%s at %q: %v", p, rev, err)
	}
	return doc
}

// editJSON changes the export file p on disk with edit.
func (sc *scenario) editJSON(p string, edit func(map[string]any)) {
	sc.t.Helper()
	doc := sc.readJSON("", p)
	edit(doc)
	sc.write(map[string]string{p: jsonDoc(sc.t, doc)})
}

// itemNames names each item as "<doctype> <name>".
func itemNames(items []Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Doctype+" "+it.Name)
	}
	return out
}

// pushExcludesWithout is pushExcludes without the entries of drop.
func pushExcludesWithout(drop ...string) string {
	return strings.Join(slices.DeleteFunc(strings.Split(pushExcludes, ","), func(s string) bool {
		return slices.Contains(drop, s)
	}), ",")
}

// seedScript adds a Server Script of the module Projects.
func seedScript(s *sitetest.Site, name string) {
	s.Seed("Server Script", name, map[string]any{
		"module": "Projects", "script_type": "API", "api_method": name, "script": name + " = 1",
	})
}

// Every update a push sends carries the modified it was based on, the
// site branch's, for a whole document, a row of a rows type and a Flow
// record alike. The fake site fails the test on an update without one.
func TestPushNeverUpdatesWithoutModified(t *testing.T) {
	sc := cloneSiteExcluding(t, pushExcludesWithout("custom_field"), func(s *sitetest.Site) {
		s.Seed("DocType", "Note", map[string]any{"module": "Projects"})
		s.Seed("Custom Field", "Note-isbn", map[string]any{
			"dt": "Note", "fieldname": "isbn", "label": "ISBN", "fieldtype": "Data", "is_system_generated": 0,
		})
		seedTool(s, "echo")
	})
	fieldsFile := export.FilePath(site.EntityCustomField, "Note", "Projects")
	sc.editJSON(fieldsFile, func(doc map[string]any) {
		rows, _ := rowMaps(doc["custom_fields"])
		rows[0]["label"] = "Book number"
	})
	sc.write(map[string]string{calcCode: "x = 4\n", "flow/flow_tool/echo.py": "return 1\n"})
	sc.commit("edit three documents")
	// The site branch before the push: the push moves it on.
	base := map[string]string{}
	for _, p := range []string{calcJSON, "flow/flow_tool/echo.json"} {
		doc := sc.readJSON(siteBranch, p)
		base[doc["doctype"].(string)+"/"+doc["name"].(string)], _ = doc["modified"].(string)
	}
	rows, _ := rowMaps(sc.readJSON(siteBranch, fieldsFile)["custom_fields"])
	base["Custom Field/Note-isbn"], _ = rows[0]["modified"].(string)

	res := sc.mustPush(Options{})
	want := []string{"Server Script calc", "Custom Field Note-isbn", "Flow Tool echo"}
	got := itemNames(res.Written)
	if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
		t.Fatalf("written %q, want %q", got, want)
	}
	puts := sc.puts()
	if len(puts) != len(base) {
		t.Fatalf("updates of %d documents, want %d: %q", len(puts), len(base), sc.sent())
	}
	for doc, modified := range base {
		bodies := puts[doc]
		if len(bodies) != 1 {
			t.Fatalf("%d updates of %s, want 1", len(bodies), doc)
		}
		if got, _ := bodies[0]["modified"].(string); modified == "" || got != modified {
			t.Errorf("the update of %s sent modified %q, want the site branch's %q", doc, got, modified)
		}
	}
}

// Flow records are created in dependency order, Tools and Skills before
// the Agents that use them and Agents before their Triggers, and deleted
// in the reverse order (ADR 0013). The fake site refuses a write whose link
// target is missing and a delete of a linked record, as Frappe does.
func TestPushWritesFlowInDependencyOrder(t *testing.T) {
	flowExcludes := pushExcludesWithout("flow_trigger", "flow_skill")
	sc := cloneSiteExcluding(t, flowExcludes, func(s *sitetest.Site) {
		s.SetMeta("Flow Trigger", map[string]sitetest.Field{
			"agent": {Type: "Link", Options: "Flow Agent"}, "is_system_generated": {Type: "Check"},
		})
		s.SetMeta("Flow Skill", map[string]sitetest.Field{"is_system_generated": {Type: "Check"}})
		s.LinkRow("Flow Agent", "tools", "tool", "Flow Tool")
		s.Link("Flow Trigger", "agent", "Flow Agent")
		seedTool(s, "old_tool")
		s.Seed("Flow Agent", "old_agent", map[string]any{
			"is_system_generated": 0, "tools": []any{map[string]any{"tool": "old_tool"}},
		})
	})
	sc.remove("flow/flow_agent/old_agent.json", "flow/flow_tool/old_tool.json")
	sc.write(map[string]string{
		"flow/flow_trigger/nightly.json": jsonDoc(t, map[string]any{
			"doctype": "Flow Trigger", "name": "nightly", "agent": "planner",
		}),
		"flow/flow_agent/planner.json": jsonDoc(t, map[string]any{
			"doctype": "Flow Agent", "name": "planner", "tools": []any{map[string]any{"tool": "grep"}},
		}),
		"flow/flow_tool/grep.json":       jsonDoc(t, map[string]any{"doctype": "Flow Tool", "name": "grep"}),
		"flow/flow_skill/summarize.json": jsonDoc(t, map[string]any{"doctype": "Flow Skill", "name": "summarize"}),
	})
	sc.commit("replace the agent")

	res := sc.mustPush(Options{AllowDelete: true})
	want := []string{
		"POST Flow Skill/summarize", "POST Flow Tool/grep", "POST Flow Agent/planner",
		"POST Flow Trigger/nightly", "DELETE Flow Agent/old_agent", "DELETE Flow Tool/old_tool",
	}
	if got := sc.sent(); !slices.Equal(got, want) {
		t.Errorf("writes\n got %q\nwant %q", got, want)
	}
	if len(res.Written) != len(want) || len(res.Failed) != 0 {
		t.Errorf("written %q, failed %q", itemNames(res.Written), itemNames(res.Failed))
	}
}

// A push reassembles a document from its JSON and sibling files: an edited
// sibling sends its code, and a deleted one empties the field.
func TestPushSendsSiblingFiles(t *testing.T) {
	t.Run("edited", func(t *testing.T) {
		sc := cloneSite(t, nil)
		sc.editCalc()
		sc.mustPush(Options{})
		if got := sc.onlyPut("Server Script/calc")["script"]; got != "x = 4\n" {
			t.Errorf("the update sent script %q, want calc.py's", got)
		}
	})
	// Ported from the legacy TestPushMissingSiblingSendsEmptyValue: a
	// sibling file that is gone means an empty value (ADR 0013, decision 4).
	t.Run("deleted", func(t *testing.T) {
		sc := cloneSite(t, nil)
		sc.remove(calcCode)
		sc.commit("empty calc")
		sc.mustPush(Options{})
		if got, held := sc.onlyPut("Server Script/calc")["script"]; !held || got != "" {
			t.Errorf("the update sent script %q (present %v), want it empty", got, held)
		}
		if doc, _ := sc.site.Get("Server Script", "calc"); doc["script"] != "" {
			t.Errorf("site script %q, want it emptied", doc["script"])
		}
	})
}

// A push never sends a field the export does not hold: the type's
// DropFields and the fields the site's meta types Password, even when the
// local file carries them. A Flow Agent's tool rows, exported without
// their names, go back with the names of the site's rows at their places.
func TestPushNeverSendsDroppedFields(t *testing.T) {
	sc := cloneSite(t, func(s *sitetest.Site) {
		s.SetMeta("Flow Agent", map[string]sitetest.Field{
			"agent_name": {Type: "Data"}, "tools": {Type: "Table", Options: "Flow Agent Tool"},
			"is_system_generated": {Type: "Check"}, "app": {Type: "Data"}, "api_secret": {Type: "Password"},
		})
		seedTool(s, "echo")
		seedTool(s, "count")
		s.Seed("Flow Agent", "helper", map[string]any{
			"agent_name": "helper", "is_system_generated": 0, "app": "", "api_secret": "s3cret",
			"tools": []any{
				map[string]any{"tool": "echo", "name": "row-echo", "parent": "helper", "idx": 1},
				map[string]any{"tool": "count", "name": "row-count", "parent": "helper", "idx": 2},
			},
		})
	})
	if _, held := sc.readJSON("HEAD", agentJSON)["api_secret"]; held {
		t.Fatal("the clone exported the Password field")
	}
	before, _ := sc.site.Get("Flow Agent", "helper")
	siteRows, _ := rowMaps(before["tools"])
	sc.editJSON(agentJSON, func(doc map[string]any) {
		doc["agent_name"] = "helper v2"
		doc["is_system_generated"], doc["app"], doc["api_secret"] = 1, "my_app", "hunter2"
	})
	sc.commit("rename helper")

	sc.mustPush(Options{})
	body := sc.onlyPut("Flow Agent/helper")
	for _, field := range []string{"is_system_generated", "app", "api_secret", "owner", "creation", "modified_by"} {
		if v, held := body[field]; held {
			t.Errorf("the update sent %s = %v", field, v)
		}
	}
	if body["agent_name"] != "helper v2" {
		t.Errorf("agent_name %v", body["agent_name"])
	}
	rows, _ := rowMaps(body["tools"])
	if len(rows) != len(siteRows) {
		t.Fatalf("sent %d tool rows, want %d", len(rows), len(siteRows))
	}
	for i, row := range rows {
		if row["name"] == nil || row["name"] != siteRows[i]["name"] || row["tool"] != siteRows[i]["tool"] {
			t.Errorf("row %d sent as %v, want the site's name %v for tool %v",
				i+1, row, siteRows[i]["name"], siteRows[i]["tool"])
		}
	}
	if doc, _ := sc.site.Get("Flow Agent", "helper"); doc["api_secret"] != "s3cret" {
		t.Errorf("the site's secret is %v", doc["api_secret"])
	}
}

// A body keeps rows past the site's last unnamed, so Frappe creates them,
// and a create's rows carry no name at all. A row of a rows type leaves
// out the Password fields named under its rows key.
func TestOutgoingBody(t *testing.T) {
	def, _ := site.Lookup(site.EntityFlowAgent)
	c := Change{Local: map[string]any{
		"name": "helper", "modified": oldStamp, "__onload": map[string]any{},
		"tools": []any{map[string]any{"tool": "a", "name": "stale"}, map[string]any{"tool": "b"}},
	}}
	siteDoc := map[string]any{"tools": []any{map[string]any{"tool": "x", "name": "row1"}}}
	body := outgoing(def, c, siteDoc, nil)
	want := []any{map[string]any{"tool": "a", "name": "row1"}, map[string]any{"tool": "b"}}
	if got := mustJSON(t, body["tools"]); string(got) != string(mustJSON(t, want)) {
		t.Errorf("rows %s, want %s", got, mustJSON(t, want))
	}
	for _, field := range []string{"modified", "__onload"} {
		if _, held := body[field]; held {
			t.Errorf("the body holds %s", field)
		}
	}
	if created := outgoing(def, c, nil, nil); strings.Contains(string(mustJSON(t, created)), `"name":"stale"`) {
		t.Errorf("a create's rows kept a name: %v", created["tools"])
	}
	cf, _ := site.Lookup(site.EntityCustomField)
	row := outgoing(cf, Change{Local: map[string]any{"name": "Note-x", "fieldname": "x", "default": "secret"}},
		nil, site.Secrets{"custom_fields.default": true})
	if _, held := row["default"]; held || row["fieldname"] != "x" {
		t.Errorf("the row body %v holds its Password field or lost its own", row)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A push skips what the site already holds: a commit that changes only
// modified plans nothing and asks the site nothing, and a document equal
// to the site's copy is skipped without a write.
func TestPushSkipsUnchanged(t *testing.T) {
	t.Run("only modified", func(t *testing.T) {
		sc := cloneSite(t, nil)
		sc.editJSON(calcJSON, func(doc map[string]any) { doc["modified"] = newStamp })
		sc.commit("touch calc")
		before := len(sc.site.Requests())
		res := sc.mustPush(Options{})
		if len(res.Written)+len(res.Skipped)+len(res.Failed) != 0 {
			t.Errorf("result %+v, want nothing pushed", res)
		}
		if after := len(sc.site.Requests()); after != before {
			t.Errorf("the push made %d requests, want none", after-before)
		}
	})
	t.Run("site holds it", func(t *testing.T) {
		sc := cloneSite(t, nil)
		sc.site.Set("Server Script", "calc", "script", "x = 4\n")
		sc.baseWrites = len(sc.site.Writes())
		sc.editCalc()
		res := sc.mustPush(Options{Force: true})
		if got := itemNames(res.Skipped); !slices.Equal(got, []string{"Server Script calc"}) || len(res.Written) != 0 {
			t.Errorf("skipped %q, written %q; want calc skipped", got, itemNames(res.Written))
		}
		sc.wantNoWrites()
	})
}

// A TimestampMismatchError while writing, after the preflight passed, is a
// conflict for that document: exit 3, the document failed with
// site_changed and the update not sent again.
func TestPushConflictDuringWrite(t *testing.T) {
	sc := cloneSite(t, nil)
	sc.editCalc()
	edited := false
	sc.site.BeforeWrite(func(r sitetest.Request) {
		if r.Method == http.MethodPut && !edited {
			edited = true
			sc.site.Set("Server Script", "calc", "script", "x = 9")
		}
	})

	res, err := sc.push(Options{})
	e := wantCode(t, err, errs.CodeSiteChanged)
	if !strings.Contains(e.Message, "Server Script calc changed on the site during the push") {
		t.Errorf("message %q", e.Message)
	}
	if res == nil || len(res.Failed) != 1 || res.Failed[0].Code != errs.CodeSiteChanged || len(res.Written) != 0 {
		t.Fatalf("result %+v, want calc failed with site_changed", res)
	}
	if got := sc.sent(); !slices.Equal(got, []string{"PUT Server Script/calc"}) {
		t.Errorf("writes %q, want one update of calc", got)
	}
	if doc, _ := sc.site.Get("Server Script", "calc"); doc["script"] != "x = 9" {
		t.Errorf("site script %q, want the site's edit kept", doc["script"])
	}
}

// When the site refuses document k of n, the push stops: the documents
// before it are written, it failed with the site's message, the rest are
// not sent, and the push exits 1 with push_incomplete. The edits stay in
// the work tree and HEAD, which gains only the merge recording a.
func TestPushStopsAtTheFirstFailure(t *testing.T) {
	sc := cloneSite(t, func(s *sitetest.Site) {
		for _, name := range []string{"a", "b", "c"} {
			seedScript(s, name)
		}
	})
	sc.write(map[string]string{
		"projects/server_script/a.py": "a = 2\n", "projects/server_script/b.py": "b = 2\n",
		"projects/server_script/c.py": "c = 2\n",
	})
	sc.commit("edit a, b and c")
	head, _ := sc.refs()
	sc.site.FailOn(http.MethodPut, "Server Script", "b", http.StatusExpectationFailed,
		"ValidationError", "b is not a valid script")

	res, err := sc.push(Options{})
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodePushIncomplete || errs.ExitCode(err) != errs.ExitFailure {
		t.Fatalf("err %v, want push_incomplete exit 1", err)
	}
	if want := "pushed 1 of 3 documents; Server Script b failed and 1 was not sent"; e.Message != want {
		t.Errorf("message %q, want %q", e.Message, want)
	}
	var text bytes.Buffer
	if err := res.RenderText(&text, false); err != nil {
		t.Fatal(err)
	}
	want := "updated  Server Script a\nfailed   Server Script b: b is not a valid script\nnot sent Server Script c\n"
	if text.String() != want {
		t.Errorf("summary:\n%s\nwant:\n%s", text.String(), want)
	}
	if got := sc.sent(); !slices.Equal(got, []string{"PUT Server Script/a", "PUT Server Script/b"}) {
		t.Errorf("writes %q, want a and b only", got)
	}
	if res.Failed[0].Code != errs.CodeSiteError {
		t.Errorf("failed code %q", res.Failed[0].Code)
	}
	// HEAD moves only by the merge that records a's write (record.go).
	if parent := sc.git("rev-parse", "HEAD^1"); parent != head || sc.git("status", "--porcelain") != "" {
		t.Errorf("the push moved HEAD past its record merge or changed the work tree")
	}
	if data, _ := os.ReadFile(filepath.Join(sc.dir, "projects/server_script/b.py")); string(data) != "b = 2\n" {
		t.Errorf("b.py holds %q, want the edit kept", data)
	}
}

// A dry run returns the plan and writes nothing.
func TestPushDryRunWritesNothing(t *testing.T) {
	sc := cloneSite(t, nil)
	sc.editCalc()
	res := sc.mustPush(Options{DryRun: true})
	if !res.DryRun || !slices.Equal(itemNames(res.Planned), []string{"Server Script calc"}) {
		t.Errorf("result %+v, want calc planned", res)
	}
	sc.wantNoWrites()
}

// A Flow Trigger the site saved with another run_as than the one sent is
// reported as a rewrite with a warning; the same one is not.
func TestPushReportsRunAsRewrite(t *testing.T) {
	def, _ := site.Lookup(site.EntityFlowTrigger)
	log := &eventLog{}
	w := &writer{r: newReporter(log), res: &Result{}}
	it := Item{Doctype: "Flow Trigger", Name: "nightly"}
	sent := map[string]any{"run_as": "bob@example.com"}
	w.checkRunAs(def, it, sent, map[string]any{"run_as": "bob@example.com"})
	if len(w.res.Rewritten) != 0 {
		t.Fatalf("rewritten %+v for the same run_as", w.res.Rewritten)
	}
	w.checkRunAs(def, it, sent, map[string]any{"run_as": "key@example.com"})
	want := Rewrite{
		Doctype: "Flow Trigger", Name: "nightly", Field: "run_as", Sent: "bob@example.com", Got: "key@example.com",
	}
	if !slices.Equal(w.res.Rewritten, []Rewrite{want}) || len(log.warnings()) != 1 {
		t.Errorf("rewritten %+v, warnings %q", w.res.Rewritten, log.warnings())
	}
}

// A created document waits for the one it links, and updates that link
// each other in a cycle, which none can wait out, go in path order once
// nothing else is ready.
func TestOrderedLinkCycleAmongUpdates(t *testing.T) {
	mk := func(name string, a Action) Checked {
		return Checked{Change: Change{
			Type: site.EntityFlowAgent, Doctype: "Flow Agent", Name: name, Action: a,
			Path: "flow/flow_agent/" + name + ".json",
		}}
	}
	p := &Prepared{
		Changes: []Checked{mk("a", Update), mk("b", Update), mk("c", Create), mk("d", Create)},
		Links: map[DocKey][]DocKey{
			{"Flow Agent", "a"}: {{"Flow Agent", "b"}}, {"Flow Agent", "b"}: {{"Flow Agent", "a"}},
			{"Flow Agent", "c"}: {{"Flow Agent", "d"}},
		},
	}
	var got []string
	for _, c := range ordered(p) {
		got = append(got, c.Name)
	}
	if want := []string{"d", "c", "a", "b"}; !slices.Equal(got, want) {
		t.Errorf("order %q, want %q", got, want)
	}
}
