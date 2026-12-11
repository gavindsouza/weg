package export

import (
	"slices"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/site"
)

// A Report's three code fields become siblings of its JSON, an empty one
// is listed for removal, and Assemble reads the document back whole.
func TestEntityFilesAndAssemble(t *testing.T) {
	const jsonPath = "custom/report/open/open.json"
	doc := map[string]any{
		"name": "Open", "report_script": "result = []\n", "javascript": "", "query": "select 1\n\n", "json": "{}",
	}
	files, removed, err := EntityFiles(site.EntityReport, jsonPath, doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	read := map[string][]byte{}
	var paths []string
	for _, f := range files {
		read[f.Path] = f.Data
		paths = append(paths, f.Path)
	}
	want := []string{jsonPath, "custom/report/open/open.py", "custom/report/open/open.sql"}
	if !slices.Equal(paths, want) {
		t.Errorf("files = %q, want %q", paths, want)
	}
	if gone := []string{"custom/report/open/open.js"}; !slices.Equal(removed, gone) {
		t.Errorf("removed = %q, want %q", removed, gone)
	}
	if got := string(read[jsonPath]); got != "{\n  \"json\": \"{}\",\n  \"name\": \"Open\"\n}" {
		t.Errorf("JSON = %s", got)
	}
	if _, held := doc["report_script"]; !held {
		t.Error("EntityFiles changed the document it was given")
	}

	got, err := Assemble(site.EntityReport, jsonPath, FilesReader(read))
	if err != nil {
		t.Fatal(err)
	}
	whole := map[string]any{"name": "Open", "report_script": "result = []\n", "query": "select 1\n\n", "json": "{}"}
	if len(got) != len(whole) {
		t.Errorf("assembled = %v, want %v", got, whole)
	}
	for k, v := range whole {
		if got[k] != v {
			t.Errorf("assembled %s = %#v, want %#v", k, got[k], v)
		}
	}
}

// A Flow Trigger's export leaves out its DropFields, the Password fields
// its meta names at the top and in rows, and its rows' metadata; the rows
// keep their link field and order, and the given document keeps its row
// names for the replay.
func TestEntityFilesDropsWhatIsNeverExported(t *testing.T) {
	const jsonPath = "flow/flow_trigger/on_todo.json"
	row := func(name, role string) map[string]any {
		return map[string]any{
			"name": name, "parent": "On ToDo", "parenttype": "Flow Trigger", "parentfield": "roles",
			"owner": "a@example.com", "creation": "2026-10-20 08:00:00", "modified": "2026-10-20 08:00:00",
			"idx": 1, "role": role, "token": "****",
		}
	}
	doc := map[string]any{
		"name": "On ToDo", "owner": "a@example.com", "modified": "2026-10-20 09:00:00",
		"is_system_generated": 0, "app": nil, "last_fired_at": "2026-10-20 10:00:00", "api_key": "*****",
		"condition": "True\n", "roles": []any{row("r1", "System Manager"), row("r2", "Guest")},
	}
	secrets := site.Secrets{"api_key": true, "roles.token": true}
	files, _, err := EntityFiles(site.EntityFlowTrigger, jsonPath, doc, secrets)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"modified\": \"2026-10-20 09:00:00\",\n  \"name\": \"On ToDo\",\n  \"owner\": \"a@example.com\",\n" +
		"  \"roles\": [\n    {\n      \"idx\": 1,\n      \"role\": \"System Manager\"\n    },\n" +
		"    {\n      \"idx\": 1,\n      \"role\": \"Guest\"\n    }\n  ]\n}"
	if got := string(files[0].Data); got != want {
		t.Errorf("JSON =\n%s\nwant\n%s", got, want)
	}
	if len(files) != 2 || files[1].Path != "flow/flow_trigger/on_todo.condition.py" {
		t.Errorf("files = %v", files)
	}
	if first, _ := doc["roles"].([]any)[0].(map[string]any); first["name"] != "r1" || doc["api_key"] == nil {
		t.Error("EntityFiles changed the document it was given")
	}
}

// A JSON written before sibling files keeps its own copy of a code field
// when no sibling is there; a sibling wins over it.
func TestAssembleKeepsAnOlderJSONCopy(t *testing.T) {
	files := map[string][]byte{"custom/server_script/a.json": []byte(`{"name": "A", "script": "old()"}`)}
	doc, err := Assemble(site.EntityServerScript, "custom/server_script/a.json", FilesReader(files))
	if err != nil || doc["script"] != "old()" {
		t.Fatalf("doc = %v, %v; want the JSON's script", doc, err)
	}
	files["custom/server_script/a.py"] = []byte("new()")
	doc, _ = Assemble(site.EntityServerScript, "custom/server_script/a.json", FilesReader(files))
	if doc["script"] != "new()" {
		t.Errorf("script = %v, want the sibling's", doc["script"])
	}
	if _, err = Assemble(site.EntityServerScript, "custom/server_script/b.json", FilesReader(files)); err == nil {
		t.Error("Assemble read a document that is not there")
	}
}

func TestEntityOfSibling(t *testing.T) {
	for p, want := range map[string]string{
		"custom/server_script/greet.py":        "custom/server_script/greet.json",
		"custom/client_script/hint.js":         "custom/client_script/hint.json",
		"custom/report/open/open.sql":          "custom/report/open/open.json",
		"custom/print_format/invoice.css":      "custom/print_format/invoice.json",
		"custom/print_format/invoice.css.html": "custom/print_format/invoice.css.json",
		"custom/server_script/greet.json":      "",
		"custom/server_script/greet.js":        "",
		"custom/report/open.py":                "",
		"custom/report/open/other.py":          "",
		"custom/custom_field/note.py":          "",
		"custom/workspace/home.py":             "",
		".weg/server_script/greet.py":          "",
		"server_script/greet.py":               "",
	} {
		got, ok := EntityOfSibling(p)
		if got != want || ok != (want != "") {
			t.Errorf("EntityOfSibling(%q) = %q, %v; want %q", p, got, ok, want)
		}
	}
	if got := SiblingPaths(site.EntityPrintFormat, "custom/print_format/invoice.json"); !slices.Equal(got,
		[]string{"custom/print_format/invoice.html", "custom/print_format/invoice.css"}) {
		t.Errorf("SiblingPaths = %q", got)
	}
}
