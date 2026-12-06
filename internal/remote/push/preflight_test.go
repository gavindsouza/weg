package push

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/progress"
	"github.com/gavindsouza/weg/internal/remote/pull"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/remote/site/sitetest"
	"github.com/gavindsouza/weg/internal/run"
)

// pushExcludes keeps a clone to Server Scripts, Flow Agents and Flow Tools,
// so the fake site's lists stay small.
const pushExcludes = "doctype,custom_field,property_setter,client_script,report," +
	"print_format,workflow,notification,workspace,letter_head,flow_trigger,flow_skill"

const (
	calcJSON  = "projects/server_script/calc.json"
	calcCode  = "projects/server_script/calc.py"
	agentJSON = "flow/flow_agent/helper.json"
)

// eventLog records the events a preflight reports.
type eventLog struct{ events []progress.Event }

func (l *eventLog) Event(ev progress.Event) { l.events = append(l.events, ev) }

// warnings returns the text of every warning, in order.
func (l *eventLog) warnings() []string {
	var out []string
	for _, ev := range l.events {
		if ev.Kind == progress.EventWarn {
			out = append(out, ev.Text)
		}
	}
	return out
}

// scenario is an export cloned from a fake site, which a test then edits
// and commits as a person would.
type scenario struct {
	*fixture
	site   *sitetest.Site
	events *eventLog
	// baseWrites is how many requests the site logged as writes before the
	// push under test: the clone's POSTed method calls, which only read, and
	// any write a test makes to set the site up.
	baseWrites int
}

// cloneSite clones a fake site holding the Server Script calc, and what
// seed adds, into a new export named acme. The site declares the meta of
// Flow Agent, its tools table and Flow Tool.
func cloneSite(t *testing.T, seed func(*sitetest.Site)) *scenario {
	t.Helper()
	return cloneSiteExcluding(t, pushExcludes, seed)
}

// cloneSiteExcluding is cloneSite with the clone's --exclude list.
func cloneSiteExcluding(t *testing.T, exclude string, seed func(*sitetest.Site)) *scenario {
	t.Helper()
	gitEnv(t)
	s := sitetest.New(t)
	s.SetMeta("Flow Agent", map[string]sitetest.Field{
		"agent_name": {Type: "Data"}, "fallback_agent": {Type: "Link", Options: "Flow Agent"},
		"tools": {Type: "Table", Options: "Flow Agent Tool"}, "is_system_generated": {Type: "Check"},
	})
	s.SetMeta("Flow Agent Tool", map[string]sitetest.Field{"tool": {Type: "Link", Options: "Flow Tool"}})
	s.SetMeta("Flow Tool", map[string]sitetest.Field{
		"tool_name": {Type: "Data"}, "code": {Type: "Code"}, "is_system_generated": {Type: "Check"},
	})
	s.Seed("Server Script", "calc", map[string]any{
		"module": "Projects", "script_type": "API", "api_method": "calc", "script": "x = 2",
	})
	if seed != nil {
		seed(s)
	}
	dir := filepath.Join(t.TempDir(), "acme")
	err := pull.Clone(t.Context(), []string{s.URL(), dir}, pull.CloneOptions{
		APIKey: "key", APISecret: "secret", NonInteractive: true, Runner: run.Exec{}, Exclude: exclude,
	})
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	return &scenario{
		fixture: &fixture{t: t, root: dir, dir: dir}, site: s, events: &eventLog{}, baseWrites: len(s.Writes()),
	}
}

// seedTool adds a Flow Tool the site made itself.
func seedTool(s *sitetest.Site, name string) {
	s.Seed("Flow Tool", name, map[string]any{"tool_name": name, "is_system_generated": 0})
}

// preflight runs the preflight on the export with opts.
func (sc *scenario) preflight(opts Options) (*Prepared, error) {
	sc.t.Helper()
	opts.Dir, opts.Runner, opts.Events = sc.dir, run.Exec{}, sc.events
	return Preflight(sc.t.Context(), opts)
}

// mustPreflight runs the preflight and fails the test on an error.
func (sc *scenario) mustPreflight(opts Options) *Prepared {
	sc.t.Helper()
	p, err := sc.preflight(opts)
	if err != nil {
		sc.t.Fatalf("Preflight: %v", err)
	}
	return p
}

// refs returns HEAD and the site branch's tip.
func (sc *scenario) refs() (head, tip string) {
	sc.t.Helper()
	return sc.git("rev-parse", "HEAD"), sc.git("rev-parse", siteBranch)
}

// wantRefused checks that err refuses with code and exit 3, that its
// message names every one of names, that the site received no write and
// that HEAD and the site branch are still head and tip.
func (sc *scenario) wantRefused(err error, code, head, tip string, names ...string) {
	sc.t.Helper()
	e := wantCode(sc.t, err, code)
	if got := errs.ExitCode(err); got != errs.ExitRefused {
		sc.t.Errorf("exit code %d, want 3", got)
	}
	for _, name := range names {
		if !strings.Contains(e.Message, name) {
			sc.t.Errorf("message %q does not name %q", e.Message, name)
		}
	}
	sc.wantNoWrites()
	if gotHead, gotTip := sc.refs(); gotHead != head || gotTip != tip {
		sc.t.Errorf("refs moved: HEAD %s -> %s, site branch %s -> %s", head, gotHead, tip, gotTip)
	}
}

// wantNoWrites checks that the site's request log holds no write past
// baseWrites.
func (sc *scenario) wantNoWrites() {
	sc.t.Helper()
	if w := sc.site.Writes()[sc.baseWrites:]; len(w) != 0 {
		sc.t.Errorf("the site received %d writes, want none: %+v", len(w), w)
	}
}

// editCalc changes calc's code and commits it.
func (sc *scenario) editCalc() {
	sc.t.Helper()
	sc.write(map[string]string{calcCode: "x = 4\n"})
	sc.commit("edit calc")
}

// siteModified is the modified the site holds for a document.
func (sc *scenario) siteModified(doctype, name string) string {
	sc.t.Helper()
	doc, ok := sc.site.Get(doctype, name)
	if !ok {
		sc.t.Fatalf("the site has no %s %s", doctype, name)
	}
	m, _ := doc["modified"].(string)
	return m
}

// change returns the prepared change of name, failing the test without one.
func change(t *testing.T, p *Prepared, name string) Checked {
	t.Helper()
	for _, c := range p.Changes {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no change of %s in %+v", name, summary(p.Plan.Changes))
	return Checked{}
}

// A document edited on the site since the last pull refuses the whole push
// with exit 3, naming it, before anything is written; HEAD and the site
// branch stay where they were.
func TestPreflightRefusesSiteChange(t *testing.T) {
	sc := cloneSite(t, nil)
	sc.site.Set("Server Script", "calc", "script", "x = 3")
	sc.editCalc()
	head, tip := sc.refs()

	_, err := sc.preflight(Options{AllowDelete: true})
	sc.wantRefused(err, errs.CodeSiteChanged, head, tip, "1 document changed on the site since the last pull",
		"Server Script calc changed on the site (site "+sc.siteModified("Server Script", "calc"))
	if e := wantCode(t, err, errs.CodeSiteChanged); !strings.Contains(e.Hint, "--force sends edits") {
		t.Errorf("hint %q", e.Hint)
	}
}

// An update the site has not changed sends the site branch's modified.
func TestPreflightUpdateSendsSiteBranchModified(t *testing.T) {
	sc := cloneSite(t, nil)
	sc.editCalc()

	c := change(t, sc.mustPreflight(Options{}), "calc")
	if c.Action != Update || c.SendModified == "" || c.SendModified != c.Modified {
		t.Errorf("calc: action %s, SendModified %q, Modified %q", c.Action, c.SendModified, c.Modified)
	}
	if c.SendModified != sc.siteModified("Server Script", "calc") {
		t.Errorf("SendModified %q is not the site's", c.SendModified)
	}
	sc.wantNoWrites()
}

// --force lets an edit go over a site change, sending the site's current
// modified, and says so.
func TestPreflightForceSendsTheSitesModified(t *testing.T) {
	sc := cloneSite(t, nil)
	sc.site.Set("Server Script", "calc", "script", "x = 3")
	sc.editCalc()

	c := change(t, sc.mustPreflight(Options{Force: true}), "calc")
	if want := sc.siteModified("Server Script", "calc"); c.SendModified != want || c.SendModified == c.Modified {
		t.Errorf("SendModified %q, want the site's %q (site branch %q)", c.SendModified, want, c.Modified)
	}
	if w := sc.events.warnings(); len(w) != 1 || !strings.Contains(w[0], "Server Script calc changed on the site") {
		t.Errorf("warnings %q", w)
	}
	sc.wantNoWrites()
}

// --force never applies to a deletion: a deleted document changed on the
// site still refuses.
func TestPreflightForceNeverDeletesOverASiteChange(t *testing.T) {
	sc := cloneSite(t, nil)
	sc.site.Set("Server Script", "calc", "script", "x = 3")
	sc.remove(calcJSON, calcCode)
	sc.commit("delete calc")
	head, tip := sc.refs()

	_, err := sc.preflight(Options{Force: true, AllowDelete: true})
	sc.wantRefused(err, errs.CodeSiteChanged, head, tip, "Server Script calc changed on the site")
}

// A create of a document the site already has refuses as a site change.
func TestPreflightRefusesCreateOfExistingDocument(t *testing.T) {
	sc := cloneSite(t, nil)
	sc.site.Seed("Server Script", "extra", map[string]any{"module": "Projects", "script_type": "API"})
	sc.write(map[string]string{
		"projects/server_script/extra.json": jsonDoc(t, map[string]any{
			"doctype": "Server Script", "name": "extra", "module": "Projects", "script_type": "API",
		}),
	})
	sc.commit("add extra")
	head, tip := sc.refs()

	_, err := sc.preflight(Options{})
	sc.wantRefused(err, errs.CodeSiteChanged, head, tip, "Server Script extra already on the site")
}

// A push with nothing to send asks the site nothing.
func TestPreflightNothingToPushAsksNothing(t *testing.T) {
	sc := cloneSite(t, nil)
	before := len(sc.site.Requests())

	p := sc.mustPreflight(Options{})
	if len(p.Changes) != 0 || p.Client != nil {
		t.Errorf("changes %+v, client %v; want none", p.Changes, p.Client)
	}
	if after := len(sc.site.Requests()); after != before {
		t.Errorf("the preflight made %d requests, want none", after-before)
	}
}

// Deleting a document needs a person's yes or --allow-delete: off a
// terminal it refuses with exit 3 before anything is written, a declined
// deletion is held back, and --allow-delete asks nothing.
func TestPreflightDeletion(t *testing.T) {
	deleteCalc := func(t *testing.T) *scenario {
		t.Helper()
		sc := cloneSite(t, nil)
		sc.remove(calcJSON, calcCode)
		sc.commit("delete calc")
		return sc
	}
	t.Run("nobody to ask", func(t *testing.T) {
		sc := deleteCalc(t)
		head, tip := sc.refs()
		_, err := sc.preflight(Options{Force: true})
		sc.wantRefused(err, errs.CodeNeedsConfirmation, head, tip, "would delete 1 document or row from", "--allow-delete")
		want := []string{"Will delete from " + sc.site.URL() + ":", "  Server Script calc"}
		if w := sc.events.warnings(); !slices.Equal(w, want) {
			t.Errorf("warnings %q, want %q", w, want)
		}
	})
	t.Run("declined", func(t *testing.T) {
		sc := deleteCalc(t)
		var asked []string
		p := sc.mustPreflight(Options{Confirm: func(q string) (bool, error) {
			asked = append(asked, q)
			return false, nil
		}})
		if want := "Delete 1 document or row from " + sc.site.URL() + "?"; !slices.Equal(asked, []string{want}) {
			t.Errorf("asked %q, want %q", asked, want)
		}
		if c := change(t, p, "calc"); !c.Declined {
			t.Errorf("calc is not declined")
		}
		sc.wantNoWrites()
	})
	t.Run("confirm fails", func(t *testing.T) {
		sc := deleteCalc(t)
		head, tip := sc.refs()
		refusal := errs.Refused(errs.CodeNeedsConfirmation, "cannot ask")
		_, err := sc.preflight(Options{Confirm: func(string) (bool, error) { return false, refusal }})
		if !errors.Is(err, refusal) {
			t.Fatalf("err %v, want the confirm's", err)
		}
		sc.wantRefused(err, errs.CodeNeedsConfirmation, head, tip)
	})
	t.Run("allowed", func(t *testing.T) {
		sc := deleteCalc(t)
		p := sc.mustPreflight(Options{AllowDelete: true, Confirm: func(string) (bool, error) {
			t.Error("--allow-delete asked")
			return false, nil
		}})
		if c := change(t, p, "calc"); c.Declined || c.AlreadyGone || c.Action != Delete {
			t.Errorf("calc: %+v", c)
		}
		sc.wantNoWrites()
	})
	t.Run("already gone", func(t *testing.T) {
		sc := deleteCalc(t)
		if err := site.NewClient(sc.site.URL(), "key", "secret").DeleteDoc(t.Context(), "Server Script", "calc"); err != nil {
			t.Fatal(err)
		}
		sc.baseWrites = len(sc.site.Writes())
		p := sc.mustPreflight(Options{})
		if c := change(t, p, "calc"); !c.AlreadyGone || c.Declined {
			t.Errorf("calc: %+v, want already gone", c)
		}
		sc.wantNoWrites()
	})
}

// A child table row an update drops is a deletion too: declining it holds
// back the whole update.
func TestPreflightDeclinedRowDeletionHoldsBackTheUpdate(t *testing.T) {
	sc := cloneSite(t, func(s *sitetest.Site) {
		seedTool(s, "echo")
		seedTool(s, "count")
		s.Seed("Flow Agent", "helper", map[string]any{
			"agent_name": "helper", "is_system_generated": 0,
			"tools": []any{map[string]any{"tool": "echo"}, map[string]any{"tool": "count"}},
		})
	})
	var agent map[string]any
	if err := json.Unmarshal([]byte(sc.git("show", "HEAD:"+agentJSON)), &agent); err != nil {
		t.Fatal(err)
	}
	tools, _ := agent["tools"].([]any)
	agent["tools"] = tools[:1]
	sc.write(map[string]string{agentJSON: jsonDoc(t, agent)})
	sc.commit("drop a tool")

	p := sc.mustPreflight(Options{Confirm: func(string) (bool, error) { return false, nil }})
	if c := change(t, p, "helper"); c.Action != Update || !c.Declined {
		t.Errorf("helper: action %s, declined %v; want a declined update", c.Action, c.Declined)
	}
	if w := sc.events.warnings(); len(w) < 2 || w[1] != "  Flow Agent helper tools row 2" {
		t.Errorf("warnings %q", w)
	}
	sc.wantNoWrites()
}

// A Flow Agent linking a Flow Tool the site lacks is refused before
// anything is written, naming both; once the export adds the tool, the
// push passes and the agent is written after it.
func TestPreflightRefusesMissingLinkTarget(t *testing.T) {
	sc := cloneSite(t, nil)
	sc.write(map[string]string{agentJSON: jsonDoc(t, map[string]any{
		"doctype": "Flow Agent", "name": "helper", "agent_name": "helper",
		"tools": []any{map[string]any{"tool": "count_users"}},
	})})
	sc.commit("add helper")
	head, tip := sc.refs()

	_, err := sc.preflight(Options{})
	sc.wantRefused(err, errs.CodeMissingLinkTarget, head, tip,
		"Flow Agent helper links Flow Tool count_users (tools row 1), which the site does not have")

	sc.write(map[string]string{"flow/flow_tool/count_users.json": jsonDoc(t, map[string]any{
		"doctype": "Flow Tool", "name": "count_users", "tool_name": "count_users",
	})})
	sc.commit("add count_users")
	p := sc.mustPreflight(Options{})
	want := []DocKey{{"Flow Tool", "count_users"}}
	if got := p.Links[DocKey{"Flow Agent", "helper"}]; !slices.Equal(got, want) {
		t.Errorf("links of helper %v, want %v", got, want)
	}
	sc.wantNoWrites()
}

// A link to a document the site has passes, and one to a document this
// push deletes is missing.
func TestPreflightLinkToDeletedDocumentIsMissing(t *testing.T) {
	sc := cloneSite(t, func(s *sitetest.Site) { seedTool(s, "echo"); seedTool(s, "old") })
	sc.remove("flow/flow_tool/old.json")
	sc.write(map[string]string{agentJSON: jsonDoc(t, map[string]any{
		"doctype": "Flow Agent", "name": "helper",
		"tools": []any{map[string]any{"tool": "echo"}, map[string]any{"tool": "old"}},
	})})
	sc.commit("replace old")
	head, tip := sc.refs()

	_, err := sc.preflight(Options{AllowDelete: true})
	e := wantCode(t, err, errs.CodeMissingLinkTarget)
	want := "Flow Agent helper links Flow Tool old (tools row 2), which this push deletes; the push changed nothing"
	if e.Message != want {
		t.Errorf("message %q, want %q", e.Message, want)
	}
	sc.wantRefused(err, errs.CodeMissingLinkTarget, head, tip)
}

// Documents this push creates that link each other in a cycle cannot be
// created in any order, so the push is refused naming the cycle.
func TestPreflightRefusesLinkCycleAmongCreates(t *testing.T) {
	sc := cloneSite(t, nil)
	sc.write(map[string]string{
		agentJSON: jsonDoc(t, map[string]any{"doctype": "Flow Agent", "name": "helper", "fallback_agent": "backup"}),
		"flow/flow_agent/backup.json": jsonDoc(t, map[string]any{
			"doctype": "Flow Agent", "name": "backup", "fallback_agent": "helper",
		}),
	})
	sc.commit("add two agents")
	head, tip := sc.refs()

	_, err := sc.preflight(Options{})
	sc.wantRefused(err, errs.CodeMissingLinkTarget, head, tip,
		"Flow Agent backup -> Flow Agent helper -> Flow Agent backup")
}

// A Flow push to a site without the Flow doctypes is refused before
// anything is written.
func TestPreflightRefusesFlowOnSiteWithoutFlow(t *testing.T) {
	sc := cloneSite(t, nil)
	sc.site.SetDocTypes()
	sc.write(map[string]string{"flow/flow_tool/echo.json": jsonDoc(t, map[string]any{
		"doctype": "Flow Tool", "name": "echo",
	})})
	sc.commit("add echo")
	head, tip := sc.refs()

	_, err := sc.preflight(Options{})
	def, _ := site.Lookup(site.EntityFlowTool)
	sc.wantRefused(err, errs.CodeDoctypeMissing, head, tip,
		"the site has no Flow Tool DocType (Frappe "+def.MinFrappe+" or later)")
}

// A push refuses while the team's copy of the site branch is ahead of the
// export's, before it asks the site anything.
func TestPreflightRefusesSiteBranchBehindTeam(t *testing.T) {
	sc := cloneSite(t, nil)
	tipTree := sc.git("rev-parse", siteBranch+"^{tree}")
	ahead := sc.git("commit-tree", tipTree, "-p", siteBranch, "-m", "a teammate's pull")
	sc.git("update-ref", "refs/remotes/origin/"+siteBranch, ahead)
	sc.editCalc()
	head, tip := sc.refs()
	before := len(sc.site.Requests())

	_, err := sc.preflight(Options{})
	sc.wantRefused(err, errs.CodeSiteBranchBehind, head, tip, "origin/"+siteBranch)
	if after := len(sc.site.Requests()); after != before {
		t.Errorf("the preflight made %d requests, want none", after-before)
	}
}

// A dry run asks nothing about deletions and its result plans every change,
// writing nothing.
func TestDryRunResultListsThePlan(t *testing.T) {
	sc := cloneSite(t, func(s *sitetest.Site) { seedTool(s, "echo") })
	sc.remove("flow/flow_tool/echo.json")
	sc.write(map[string]string{calcCode: "x = 4\n"})
	sc.commit("edit and delete")

	p := sc.mustPreflight(Options{DryRun: true})
	r := DryRunResult(p)
	var text bytes.Buffer
	if err := r.RenderText(&text, false); err != nil {
		t.Fatal(err)
	}
	want := "would delete Flow Tool echo\nwould update Server Script calc\n"
	if text.String() != want {
		t.Errorf("text:\n%s\nwant:\n%s", text.String(), want)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{
		`"site":"` + sc.site.URL() + `"`, `"site_branch":"` + siteBranch + `"`, `"dry_run":true`,
		`"written":[]`, `"failed":[]`, `"excluded":[]`, `"rewritten":[]`,
		`{"type":"server_script","doctype":"Server Script","name":"calc","path":"` + calcJSON + `","action":"update"}`,
	} {
		if !strings.Contains(string(data), part) {
			t.Errorf("JSON %s lacks %s", data, part)
		}
	}
	sc.wantNoWrites()
}

// A result prints one line per item, its label padded to the longest and a
// failure's error after it; an empty one prints nothing.
func TestDryRunAndResultText(t *testing.T) {
	item := func(name, action, err string) Item {
		return Item{Type: "server_script", Doctype: "Server Script", Name: name, Action: action, Error: err}
	}
	r := Result{
		Written: []Item{item("a", "create", "")}, Failed: []Item{item("b", "update", "boom")},
		Unsent: []Item{item("c", "delete", "")},
	}
	var text bytes.Buffer
	if err := r.RenderText(&text, false); err != nil {
		t.Fatal(err)
	}
	want := "created  Server Script a\nfailed   Server Script b: boom\nnot sent Server Script c\n"
	if text.String() != want {
		t.Errorf("text:\n%q\nwant:\n%q", text.String(), want)
	}
	text.Reset()
	if err := (Result{}).RenderText(&text, false); err != nil || text.Len() != 0 {
		t.Errorf("empty result printed %q (%v)", text.String(), err)
	}
}
