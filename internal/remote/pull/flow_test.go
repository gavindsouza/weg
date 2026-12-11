/*
Copyright © 2025 Gavin <me@gavv.in>

The Flow doctypes (ADR 0013): Flow Agent, Tool, Trigger and Skill export
under the fixed flow/ folder with their code and prompts in sibling files,
their history replayed from the site's Versions, and are skipped without a
message on a site that does not have them.
*/
package pull

import (
	"encoding/json"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

// flowExcludes keeps only the Flow types, and the Server Scripts the absent
// scenario holds.
const flowExcludes = "doctype,custom_field,property_setter,client_script,report,print_format,workflow," +
	"notification,workspace,letter_head"

// flowDoctypes are the four exported Flow doctypes.
var flowDoctypes = []string{"Flow Agent", "Flow Tool", "Flow Trigger", "Flow Skill"}

// flowMeta is the field meta of the Flow doctypes as Frappe 16.62.2 serves
// it, with the fields the scenario uses, and a Password field on Flow Tool
// that Frappe does not have: the export must drop it all the same.
var flowMeta = map[string][]string{
	"Flow Tool": {
		"title:Data", "slug:Data", "type:Select", "enabled:Check", "requires_confirmation:Check",
		"is_system_generated:Check", "description:Long Text", "code:Code", "api_key:Password",
	},
	"Flow Agent": {
		"title:Data", "description:Small Text", "enabled:Check", "is_system_generated:Check", "app:Data",
		"model:Link:Flow Model", "max_iterations:Int", "instructions:Long Text",
		"tools:Table MultiSelect:Flow Agent Tool", "skills:Table MultiSelect:Flow Agent Skill", "public:Check",
	},
	"Flow Agent Tool":  {"tool:Link:Flow Tool"},
	"Flow Agent Skill": {"skill:Link:Flow Skill"},
	"Flow Trigger": {
		"title:Data", "enabled:Check", "is_system_generated:Check", "app:Data", "agent:Link:Flow Agent",
		"event:Select", "run_as:Link:User", "target_doctype:Link:DocType", "doc_event:Select",
		"last_fired_at:Datetime", "condition:Code", "prompt_template:Code",
	},
	"Flow Skill": {
		"title:Data", "enabled:Check", "is_system_generated:Check", "app:Data", "description:Small Text",
		"instructions:Long Text",
	},
	"Flow Model": nil, "User": nil,
}

// The Flow scenario's export paths.
const (
	toolJSON     = "flow/flow_tool/count_users.json"
	toolPy       = "flow/flow_tool/count_users.py"
	agentJSON    = "flow/flow_agent/helper.json"
	agentPrompt  = "flow/flow_agent/helper.instructions.jinja"
	triggerJSON  = "flow/flow_trigger/on_todo.json"
	triggerCond  = "flow/flow_trigger/on_todo.condition.py"
	triggerJinja = "flow/flow_trigger/on_todo.prompt.jinja"
	skillJSON    = "flow/flow_skill/brief.json"
	skillPrompt  = "flow/flow_skill/brief.instructions.jinja"
)

// The Tool's code and the Agent's instructions through their history.
const (
	toolCodeV1   = "def main():\n    return 1\n"
	toolCodeV2   = "def main():\n    # v2\n    return frappe.db.count(\"User\")\n"
	agentPromptA = "You are helpful.\nBe brief."
	agentPromptB = "You are helpful.\nBe very brief."
	agentPromptC = "You are helpful.\nBe very brief.\nCite the tool you used."

	triggerCondition = "doc.status == \"Open\"\n"
	triggerPrompt    = "Summarise {{ doc.name }}:\n{{ doc.description }}\n"
	skillPromptText  = "Answer in one line.\nNo lists."
)

// flowRow is a child table row of a Flow Agent as Frappe stores it.
func flowRow(name, doctype, table, link, target string, idx int, clock string) map[string]any {
	return map[string]any{
		"name": name, "doctype": doctype, "parent": "Helper", "parenttype": "Flow Agent", "parentfield": table,
		"idx": idx, link: target, "owner": "alice@example.com", "creation": siteTime(clock),
		"modified": siteTime(clock), "modified_by": "alice@example.com", "docstatus": 0,
	}
}

// flowDoc is a Flow record of doctype with the standard fields Frappe adds.
func flowDoc(doctype, name, owner, created, by, modified string, fields map[string]any) map[string]any {
	doc := map[string]any{
		"doctype": doctype, "name": name, "owner": owner, "creation": siteTime(created),
		"modified": modified, "modified_by": by, "docstatus": 0, "idx": 0,
	}
	maps.Copy(doc, fields)
	return doc
}

// newFlowScenario serves a v16 site with a Flow Tool whose code was edited
// (its Version also records its Password field), an Agent whose Long Text
// instructions were edited (recorded with <br>, as Frappe formats them), a
// Trigger with both code fields, disabled since, a Skill with no Version,
// and the app-shipped Tool and Skill every v16.60+ site has.
func newFlowScenario(t *testing.T) *scenario {
	t.Helper()
	sc := newScenario(t)
	s := sc.site
	s.version = "16.62.2"
	s.apps = []map[string]any{{"app_name": "frappe", "app_version": "16.62.2"}}
	s.modules = []map[string]any{{"name": "Flow", "app_name": "frappe", "module_name": "Flow"}}
	s.clock = time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	s.meta = flowMeta
	s.users = map[string]string{
		"alice@example.com": "Alice", "bob@example.com": "Bob",
		"carol@example.com": "Carol", "dave@example.com": "Dave",
	}
	s.docs = map[string]map[string]any{}
	for _, dt := range flowDoctypes {
		s.docs["DocType/"+dt] = map[string]any{"doctype": "DocType", "name": dt, "module": "Flow"}
	}
	s.docs["Flow Tool/count_users"] = flowDoc("Flow Tool", "count_users",
		"alice@example.com", "08:00:00", "bob@example.com", siteTime("09:00:00"), map[string]any{
			"title": "Count Users", "slug": "count_users", "type": "Script", "enabled": 1,
			"requires_confirmation": 0, "is_system_generated": 0, "description": "Counts users.",
			"code": toolCodeV2, "api_key": "****************",
		})
	s.docs["Flow Agent/Helper"] = flowDoc("Flow Agent", "Helper",
		"alice@example.com", "08:30:00", "dave@example.com", siteTime("10:30:00"), map[string]any{
			"title": "Helper", "description": "Answers questions.", "enabled": 1, "is_system_generated": 0,
			"app": nil, "model": "GPT", "max_iterations": 20, "instructions": agentPromptB, "public": 0,
			"tools":  []any{flowRow("tr-1", "Flow Agent Tool", "tools", "tool", "count_users", 1, "08:30:00")},
			"skills": []any{flowRow("sr-1", "Flow Agent Skill", "skills", "skill", "Brief", 1, "08:30:00")},
		})
	s.docs["Flow Trigger/On ToDo"] = flowDoc("Flow Trigger", "On ToDo",
		"bob@example.com", "08:45:00", "carol@example.com", siteTime("11:00:00"), map[string]any{
			"title": "On ToDo", "enabled": 0, "is_system_generated": 0, "app": nil, "agent": "Helper",
			"event": "DocType Event", "run_as": "bob@example.com", "target_doctype": "ToDo",
			"doc_event": "on_update", "last_fired_at": siteTime("10:50:00"),
			"condition": triggerCondition, "prompt_template": triggerPrompt,
		})
	s.docs["Flow Skill/Brief"] = flowDoc("Flow Skill", "Brief",
		"dave@example.com", "08:15:00", "dave@example.com", siteTime("08:15:00"), map[string]any{
			"title": "Brief", "enabled": 1, "is_system_generated": 0, "app": nil,
			"description": "Short answers.", "instructions": skillPromptText,
		})
	s.docs["Flow Tool/frappe/call_api"] = flowDoc("Flow Tool", "frappe/call_api",
		"Administrator", "07:00:00", "Administrator", siteTime("07:00:00"), map[string]any{
			"title": "Call API", "slug": "frappe/call_api", "type": "Server", "enabled": 1, "is_system_generated": 1,
		})
	s.docs["Flow Skill/frappe/studio-app-building"] = flowDoc("Flow Skill", "frappe/studio-app-building",
		"Administrator", "07:00:00", "Administrator", siteTime("07:00:00"), map[string]any{
			"title": "Studio App Building", "enabled": 1, "is_system_generated": 1, "app": "frappe",
			"instructions": "Build apps.",
		})
	s.versions = []remote.VersionRecord{
		kindsVersion(t, "v-tool-1", "Flow Tool", "count_users", "bob@example.com", "09:00:00",
			saved([]any{"code", toolCodeV1, toolCodeV2}, []any{"api_key", "********", "****************"})),
		kindsVersion(t, "v-agent-1", "Flow Agent", "Helper", "dave@example.com", "10:30:00",
			saved([]any{"instructions", "You are helpful.<br>Be brief.", "You are helpful.<br>Be very brief."})),
		kindsVersion(t, "v-trigger-1", "Flow Trigger", "On ToDo", "carol@example.com", "11:00:00",
			saved([]any{"enabled", 1, 0})),
		kindsVersion(t, "v-system-1", "Flow Tool", "frappe/call_api", "Administrator", "07:30:00",
			saved([]any{"enabled", 0, 1})),
	}
	return sc
}

// cloneFlow clones the scenario's site, keeping only the types flowExcludes
// leaves, and returns what the clone reported.
func cloneFlow(t *testing.T, sc *scenario) *recorder {
	t.Helper()
	rec := &recorder{}
	err := Clone(t.Context(), []string{sc.site.srv.URL, sc.dir}, CloneOptions{
		APIKey: "key", APISecret: "secret", NonInteractive: true,
		Exclude: flowExcludes + ",server_script", Runner: run.Exec{}, Events: rec,
	})
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	return rec
}

// flowFinal is a Flow record as its export holds it: without the fields
// ADR 0013 never exports.
func flowFinal(doc map[string]any) map[string]any {
	out := maps.Clone(doc)
	for _, f := range []string{"is_system_generated", "app", "last_fired_at", "api_key"} {
		delete(out, f)
	}
	return out
}

// requireNoFlowSecrets fails the test when a commit reachable from HEAD
// adds or modifies a flow/ JSON file holding a field ADR 0013 never
// exports, a child row holding row metadata, or a record an app shipped.
func requireNoFlowSecrets(t *testing.T, sc *scenario) {
	t.Helper()
	for _, c := range strings.Fields(sc.git("rev-list", "HEAD")) {
		out := sc.git("diff-tree", "--no-commit-id", "-r", "-m", "--root", "--name-status", c, "--", "flow")
		for line := range strings.SplitSeq(out, "\n") {
			status, path, ok := strings.Cut(line, "\t")
			if !ok || status == "D" || !strings.HasSuffix(path, ".json") {
				continue
			}
			var doc map[string]any
			if err := json.Unmarshal([]byte(sc.git("show", c+":"+path)), &doc); err != nil {
				t.Fatalf("commit %.7s: %s: %v", c, path, err)
			}
			if name, _ := doc["name"].(string); strings.HasPrefix(name, "frappe/") {
				t.Errorf("commit %.7s exports the app-shipped %s at %s", c, name, path)
			}
			for _, f := range []string{"is_system_generated", "app", "last_fired_at", "api_key"} {
				if _, held := doc[f]; held {
					t.Errorf("commit %.7s: %s holds %s", c, path, f)
				}
			}
			for table, v := range doc {
				for _, row := range anyMaps(v) {
					for _, f := range remote.RowMeta {
						if _, held := row[f]; held {
							t.Errorf("commit %.7s: %s row of %s holds %s", c, path, table, f)
						}
					}
				}
			}
		}
	}
}

// A clone exports the four Flow types under flow/, their code and prompts
// in sibling files with real newlines, every replayed commit holding a
// whole document; it leaves out the fields ADR 0013 never exports, row
// metadata and app-shipped records. A pull replays a Table MultiSelect
// replaced by the site, against committed rows that carry no names.
func TestFlowTypesExportWithHistory(t *testing.T) {
	sc := newFlowScenario(t)
	cloneFlow(t, sc)
	t.Logf("clone:\n%s", sc.git("log", "--reverse", "--format=%an %aI %s", "--name-status"))

	for path, want := range map[string]string{
		toolPy: toolCodeV2, agentPrompt: agentPromptB, skillPrompt: skillPromptText,
		triggerCond: triggerCondition, triggerJinja: triggerPrompt,
	} {
		requireFile(t, sc, path, want)
	}
	for _, path := range []string{toolJSON, agentJSON, triggerJSON, skillJSON} {
		if sc.git("ls-tree", "--name-only", "HEAD", "--", path) == "" {
			t.Errorf("HEAD has no %s", path)
		}
	}

	// Each record: its create commit by its owner, then one per Version.
	requireHistory(t, "clone commits of the Tool", siblingHistory(sc, "HEAD", toolJSON, toolPy),
		"Alice "+gitTime("08:00:00")+" "+strconv.Quote(toolCodeV1),
		"Bob "+gitTime("09:00:00")+" "+strconv.Quote(toolCodeV2))
	requireHistory(t, "clone commits of the Agent", siblingHistory(sc, "HEAD", agentJSON, agentPrompt),
		"Alice "+gitTime("08:30:00")+" "+strconv.Quote(agentPromptA),
		"Dave "+gitTime("10:30:00")+" "+strconv.Quote(agentPromptB))
	requireHistory(t, "clone commits of the Trigger", siblingHistory(sc, "HEAD", triggerJSON, triggerCond),
		"Bob "+gitTime("08:45:00")+" "+strconv.Quote(triggerCondition),
		"Carol "+gitTime("11:00:00")+" "+strconv.Quote(triggerCondition))
	requireHistory(t, "clone commits of the Skill", siblingHistory(sc, "HEAD", skillJSON, skillPrompt),
		"Dave "+gitTime("08:15:00")+" "+strconv.Quote(skillPromptText))
	if out := sc.git("ls-tree", "-r", "--name-only", "HEAD", "--", "flow"); strings.Contains(out, "frappe") {
		t.Errorf("app-shipped records at HEAD:\n%s", out)
	}

	// After the clone, Carol replaces the Agent's tools (Frappe removes every
	// row and adds new ones) and Dave extends its instructions.
	cloneHead := sc.git("rev-parse", "HEAD")
	s := sc.site
	agent := maps.Clone(s.docs["Flow Agent/Helper"])
	agent["tools"] = []any{
		flowRow("tr-2", "Flow Agent Tool", "tools", "tool", "count_users", 1, "09:00:00"),
		flowRow("tr-3", "Flow Agent Tool", "tools", "tool", "echo_text", 2, "09:00:00"),
	}
	agent["instructions"], agent["modified"], agent["modified_by"] = agentPromptC, nextDay("09:30:00"), "dave@example.com"
	s.docs["Flow Agent/Helper"] = agent
	removed := flowRow("tr-1", "Flow Agent Tool", "tools", "tool", "count_users", 1, "08:30:00")
	added, _ := agent["tools"].([]any)
	replace := rows("added", []any{"tools", added[0]}, []any{"tools", added[1]})
	replace["removed"] = []any{[]any{"tools", removed}}
	pv := func(name, owner, clock string, diff map[string]any) remote.VersionRecord {
		v := kindsVersion(t, name, "Flow Agent", "Helper", owner, clock, diff)
		v.Creation = nextDay(clock)
		return v
	}
	s.versions = append(s.versions,
		pv("v-agent-2", "carol@example.com", "09:00:00", replace),
		pv("v-agent-3", "dave@example.com", "09:30:00", saved([]any{
			"instructions",
			"You are helpful.<br>Be very brief.", "You are helpful.<br>Be very brief.<br>Cite the tool you used.",
		})))
	s.clock = time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)
	if _, err := sc.pull(PullOptions{}); err != nil {
		t.Fatalf("pull: %v", err)
	}
	t.Logf("pull:\n%s", sc.git("log", "--reverse", "--format=%an %aI %s", "--name-status", cloneHead+"..HEAD"))

	requireHistory(t, "pulled commits of the Agent", siblingHistory(sc, cloneHead+"..HEAD", agentJSON, agentPrompt),
		"Carol "+nextDayGit("09:00:00")+" "+strconv.Quote(agentPromptB),
		"Dave "+nextDayGit("09:30:00")+" "+strconv.Quote(agentPromptC))
	carols := sc.git("log", "-1", "--format=%H", "--author=Carol", cloneHead+"..HEAD")
	var replaced map[string]any
	if err := json.Unmarshal([]byte(sc.git("show", carols+":"+agentJSON)), &replaced); err != nil {
		t.Fatal(err)
	}
	var tools []string
	for _, row := range anyMaps(replaced["tools"]) {
		tool, _ := row["tool"].(string)
		tools = append(tools, tool)
	}
	if strings.Join(tools, ",") != "count_users,echo_text" {
		t.Errorf("Carol's commit holds the tools %v, want [count_users echo_text]", tools)
	}

	final := map[string]map[string]any{}
	for key, path := range map[string]string{
		"Flow Tool/count_users": toolJSON, "Flow Agent/Helper": agentJSON,
		"Flow Trigger/On ToDo": triggerJSON, "Flow Skill/Brief": skillJSON,
	} {
		final[path] = flowFinal(s.docs[key])
	}
	requireWholeDocuments(t, sc.dir, final)
	requireNoFlowSecrets(t, sc)
	requireNoCodeInJSON(t, sc)
}

// On a site without Flow (v15, or v16 before Flow shipped), the one DocType
// list call is the only request that names a Flow doctype: nothing is
// listed, no Version or deletion is asked for, nothing is written under
// flow/, and neither the clone nor the pull says anything about it.
func TestFlowTypesAbsentWithoutWarnings(t *testing.T) {
	for _, version := range []string{"15.129.0", "16.56.0"} {
		t.Run(version, func(t *testing.T) {
			sc := newScenario(t)
			s := sc.site
			s.version = version
			s.apps = []map[string]any{{"app_name": "frappe", "app_version": version}}
			s.users = map[string]string{"carol@example.com": "Carol", "bob@example.com": "Bob"}
			s.docs["Server Script/Calc"] = scriptDoc("Calc", "x = 2")
			s.versions = []remote.VersionRecord{{
				Name: "v-calc-1", RefDoctype: "Server Script", Docname: "Calc", Owner: "bob@example.com",
				Creation: "2025-03-01 09:00:00.000000", Data: mustJSON(t, saved([]any{"script", "x = 1", "x = 2"})),
			}}
			rec := &recorder{}
			if err := sc.clone(CloneOptions{Exclude: flowExcludes, Events: rec}); err != nil {
				t.Fatalf("clone: %v", err)
			}
			if _, err := sc.pull(PullOptions{Events: rec}); err != nil {
				t.Fatalf("pull: %v", err)
			}

			requests := sc.site.requests()
			t.Logf("requests:\n%s", strings.Join(requests, "\n"))
			presence := 0
			for _, r := range requests {
				if !strings.Contains(r, "Flow") {
					continue
				}
				if !isPresenceCall(r) {
					t.Errorf("a request names a Flow doctype: %s", r)
					continue
				}
				presence++
			}
			if presence != 2 {
				t.Errorf("the presence call was made %d times, want once by the clone and once by the pull", presence)
			}
			for _, kind := range []EventKind{EventWarn, EventFail} {
				if texts := rec.texts(kind); len(texts) > 0 {
					t.Errorf("events of kind %d: %q", kind, texts)
				}
			}
			if out := sc.git("ls-tree", "-r", "--name-only", "HEAD", "--", "flow"); out != "" {
				t.Errorf("files under flow/:\n%s", out)
			}
		})
	}
}

// isPresenceCall reports whether a logged request is the one DocType list
// call that asks which Flow doctypes the site has.
func isPresenceCall(logged string) bool {
	path, query, _ := strings.Cut(strings.TrimPrefix(logged, "GET "), "?")
	if path != "/api/resource/DocType" {
		return false
	}
	q, err := url.ParseQuery(strings.ReplaceAll(query, "+", "%2B"))
	if err != nil || q.Get("fields") != `["name"]` {
		return false
	}
	var filters []any
	if json.Unmarshal([]byte(q.Get("filters")), &filters) != nil || len(filters) != 1 {
		return false
	}
	f, _ := filters[0].([]any)
	return len(f) == 3 && f[0] == "name" && f[1] == "in"
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
