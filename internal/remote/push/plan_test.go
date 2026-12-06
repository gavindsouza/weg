package push

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/export"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

const (
	siteBranch = "weg/site/acme"
	gitDate    = "2026-10-01T00:00:00+00:00"
	oldStamp   = "2026-10-01 10:00:00.000000"
	newStamp   = "2026-10-02 11:00:00.000000"
)

// fixture is an export in a temporary git repository: root is the work
// tree's top, dir the export's root, which may lie below it.
type fixture struct {
	t         *testing.T
	root, dir string
}

// newFixture makes a repository with an export at sub below its top and
// commits the export's site.toml. configure may change the config first.
func newFixture(t *testing.T, sub string, configure func(*site.SiteConfig)) *fixture {
	t.Helper()
	gitEnv(t)
	root := t.TempDir()
	f := &fixture{t: t, root: root, dir: filepath.Join(root, sub)}
	f.git("init", "-q", "-b", "main")
	config := site.NewSiteConfig("https://acme.example", "acme")
	if configure != nil {
		configure(config)
	}
	if err := config.Save(f.dir); err != nil {
		t.Fatal(err)
	}
	f.commit("clone")
	return f
}

// gitEnv keeps git away from the machine's configuration and fixes the
// identity and dates of the commits a test makes.
func gitEnv(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "Test", "GIT_AUTHOR_EMAIL": "test@example.com",
		"GIT_COMMITTER_NAME": "Test", "GIT_COMMITTER_EMAIL": "test@example.com",
		"GIT_AUTHOR_DATE": gitDate, "GIT_COMMITTER_DATE": gitDate,
	} {
		t.Setenv(k, v)
	}
}

// git runs git at the top of the work tree and returns its trimmed output.
func (f *fixture) git(args ...string) string {
	f.t.Helper()
	var out bytes.Buffer
	err := run.Exec{}.Run(f.t.Context(), run.Cmd{Name: "git", Args: args, Dir: f.root, Stdout: &out, Stderr: &out})
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out.Bytes())
	}
	return strings.TrimSpace(out.String())
}

// write writes files (path relative to the export -> content).
func (f *fixture) write(files map[string]string) {
	f.t.Helper()
	for p, content := range files {
		full := filepath.Join(f.dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			f.t.Fatal(err)
		}
	}
}

// remove removes files of the export.
func (f *fixture) remove(paths ...string) {
	f.t.Helper()
	for _, p := range paths {
		if err := os.Remove(filepath.Join(f.dir, p)); err != nil {
			f.t.Fatal(err)
		}
	}
}

// commit commits every change in the work tree.
func (f *fixture) commit(msg string) {
	f.t.Helper()
	f.git("add", "-A")
	f.git("commit", "-q", "--allow-empty", "-m", msg)
}

// site records HEAD as the site branch: what the site holds.
func (f *fixture) site() {
	f.t.Helper()
	f.git("branch", siteBranch)
}

// load plans a push of the export, as found from dir.
func (f *fixture) load(dir string) (*Plan, error) {
	f.t.Helper()
	return Load(f.t.Context(), LoadOptions{Dir: dir, Runner: run.Exec{}})
}

// mustLoad plans a push from the export's root and fails the test on an
// error.
func (f *fixture) mustLoad() *Plan {
	f.t.Helper()
	p, err := f.load(f.dir)
	if err != nil {
		f.t.Fatalf("Load: %v", err)
	}
	return p
}

// jsonDoc encodes a document as an export file holds it.
func jsonDoc(t *testing.T, doc map[string]any) string {
	t.Helper()
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// script is a Server Script document as the export holds it, without its
// code.
func script(name, modified string, extra ...any) map[string]any {
	doc := map[string]any{
		"doctype": "Server Script", "name": name, "script_type": "API",
		"api_method": name, "modified": modified, "modified_by": "Administrator",
	}
	for i := 0; i+1 < len(extra); i += 2 {
		key, _ := extra[i].(string)
		doc[key] = extra[i+1]
	}
	return doc
}

// summary describes changes as "<action> <type> <name> <path>[ <- <base path>]".
func summary(changes []Change) []string {
	out := make([]string, 0, len(changes))
	for _, c := range changes {
		s := string(c.Action) + " " + string(c.Type) + " " + c.Name + " " + c.Path
		if c.BasePath != "" {
			s += " <- " + c.BasePath
		}
		out = append(out, s)
	}
	return out
}

func wantChanges(t *testing.T, p *Plan, want ...string) {
	t.Helper()
	if got := summary(p.Changes); !slices.Equal(got, want) {
		t.Fatalf("changes:\n got %q\nwant %q", got, want)
	}
}

func wantCode(t *testing.T, err error, code string) *errs.Error {
	t.Helper()
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("got error %v, want code %s", err, code)
	}
	if e.Code != code || e.Exit != errs.ExitRefused {
		t.Fatalf("got code %s exit %d (%v), want %s exit 3", e.Code, e.Exit, err, code)
	}
	return e
}

func TestCreateUpdateDelete(t *testing.T) {
	f := newFixture(t, "", nil)
	f.write(map[string]string{
		"custom/server_script/edit.json": jsonDoc(t, script("edit", oldStamp)),
		"custom/server_script/edit.py":   "x = 1\n",
		"custom/server_script/gone.json": jsonDoc(t, script("gone", oldStamp)),
		"custom/server_script/gone.py":   "y = 1\n",
	})
	f.commit("site")
	f.site()
	f.write(map[string]string{
		"custom/server_script/edit.json": jsonDoc(t, script("edit", oldStamp, "disabled", 1)),
		"custom/server_script/new.json":  jsonDoc(t, script("new", oldStamp)),
		"custom/server_script/new.py":    "z = 1\n",
	})
	f.remove("custom/server_script/gone.json", "custom/server_script/gone.py")
	f.commit("local")

	p := f.mustLoad()
	wantChanges(t, p,
		"update server_script edit custom/server_script/edit.json",
		"delete server_script gone custom/server_script/gone.json",
		"create server_script new custom/server_script/new.json")
	checkDocs(t, p.Changes[0], p.Changes[1], p.Changes[2])
	if err := p.Check(); err != nil {
		t.Errorf("Check: %v", err)
	}
	if got := summary(p.Deletions()); !slices.Equal(got, []string{
		"delete server_script gone custom/server_script/gone.json",
	}) {
		t.Errorf("Deletions = %q", got)
	}
	if p.Head != f.git("rev-parse", "HEAD") || p.Branch.Start != f.git("rev-parse", siteBranch) {
		t.Errorf("Head %s, tip %s", p.Head, p.Branch.Start)
	}
}

// checkDocs checks the documents and modified of TestCreateUpdateDelete's
// changes.
func checkDocs(t *testing.T, update, del, create Change) {
	t.Helper()
	if update.Doctype != "Server Script" || update.Modified != oldStamp || update.Local["disabled"] != float64(1) ||
		update.Base["disabled"] != nil || update.Local["script"] != "x = 1\n" {
		t.Errorf("update = %+v", update)
	}
	if del.Local != nil || del.Base["script"] != "y = 1\n" || del.Modified != oldStamp {
		t.Errorf("delete = %+v", del)
	}
	if create.Base != nil || create.Modified != "" || create.Local["script"] != "z = 1\n" {
		t.Errorf("create = %+v", create)
	}
}

func TestMove(t *testing.T) {
	f := newFixture(t, "", nil)
	f.write(map[string]string{
		"custom/server_script/same.json":   jsonDoc(t, script("same", oldStamp)),
		"custom/server_script/edited.json": jsonDoc(t, script("edited", oldStamp)),
	})
	f.commit("site")
	f.site()
	f.remove("custom/server_script/same.json", "custom/server_script/edited.json")
	f.write(map[string]string{
		"sales/server_script/same.json":   jsonDoc(t, script("same", oldStamp)),
		"sales/server_script/edited.json": jsonDoc(t, script("edited", oldStamp, "module", "Sales")),
	})
	f.commit("move")
	f.write(map[string]string{"sales/server_script/same.json": jsonDoc(t, script("same", newStamp))})
	f.commit("touch same")

	// A move with the same content changes nothing on the site; one with
	// an edit is an update from its old file.
	wantChanges(t, f.mustLoad(),
		"update server_script edited sales/server_script/edited.json <- custom/server_script/edited.json")
}

func TestUnchangedContentIsNoChange(t *testing.T) {
	f := newFixture(t, "", nil)
	f.write(map[string]string{
		"custom/server_script/stamp.json": jsonDoc(t, script("stamp", oldStamp)),
		"custom/server_script/empty.json": jsonDoc(t, script("empty", oldStamp, "script", "")),
		"custom/server_script/null.json":  jsonDoc(t, script("null", oldStamp, "script", nil)),
		"custom/doctype/book/book.json": jsonDoc(t, map[string]any{
			"doctype": "DocType", "name": "Book", "module": "Custom", "modified": oldStamp,
			"fields": []any{map[string]any{"name": "f1", "fieldname": "title", "modified": oldStamp}},
		}),
	})
	f.commit("site")
	f.site()
	f.write(map[string]string{
		// Only modified and modified_by differ.
		"custom/server_script/stamp.json": jsonDoc(t, script("stamp", newStamp, "modified_by", "a@example.com")),
		// An empty or null code field and an absent one are the same.
		"custom/server_script/empty.json": jsonDoc(t, script("empty", oldStamp)),
		"custom/server_script/null.json":  jsonDoc(t, script("null", oldStamp, "script", "")),
		"custom/doctype/book/book.json": jsonDoc(t, map[string]any{
			"doctype": "DocType", "name": "Book", "module": "Custom", "modified": newStamp,
			"fields": []any{map[string]any{"name": "f1", "fieldname": "title", "modified": newStamp}},
		}),
	})
	f.commit("local")
	wantChanges(t, f.mustLoad())
}

func TestSiblingOnlyEdit(t *testing.T) {
	f := newFixture(t, "", nil)
	f.write(map[string]string{
		"custom/server_script/hook.json": jsonDoc(t, script("hook", oldStamp)),
		"custom/server_script/hook.py":   "old()\n",
	})
	f.commit("site")
	f.site()
	f.write(map[string]string{"custom/server_script/hook.py": "new()\n"})
	f.commit("local")

	p := f.mustLoad()
	wantChanges(t, p, "update server_script hook custom/server_script/hook.json")
	if c := p.Changes[0]; c.Local["script"] != "new()\n" || c.Base["script"] != "old()\n" {
		t.Errorf("script: local %q, base %q", c.Local["script"], c.Base["script"])
	}
}

// customFields is a Custom Field export file of the DocType Item.
func customFields(t *testing.T, rows ...map[string]any) string {
	t.Helper()
	list := make([]any, len(rows))
	for i, r := range rows {
		list[i] = r
	}
	return jsonDoc(t, map[string]any{"doctype": "Item", "custom_fields": list})
}

func field(name, label string) map[string]any {
	row := map[string]any{"dt": "Item", "fieldname": strings.ToLower(label), "label": label, "modified": oldStamp}
	if name != "" {
		row["name"] = name
	}
	return row
}

func TestRows(t *testing.T) {
	f := newFixture(t, "", nil)
	const file = "custom/custom_field/item.json"
	f.write(map[string]string{file: customFields(t,
		field("Item-kept", "Kept"), field("Item-edited", "Edited"), field("Item-gone", "Gone"))})
	f.commit("site")
	f.site()
	f.write(map[string]string{file: customFields(t,
		field("Item-kept", "Kept"), field("Item-edited", "Edited Label"),
		field("Item-added", "Added"), field("", "Unnamed"))})
	f.commit("local")

	p := f.mustLoad()
	wantChanges(t, p,
		"create custom_field  "+file,
		"create custom_field Item-added "+file,
		"update custom_field Item-edited "+file,
		"delete custom_field Item-gone "+file)
	for _, c := range p.Changes {
		if c.RowsFile != file || c.Doctype != "Custom Field" {
			t.Errorf("%s %s: rows file %q, doctype %q", c.Action, c.Name, c.RowsFile, c.Doctype)
		}
	}
	if c := p.Changes[0]; c.Local["label"] != "Unnamed" {
		t.Errorf("unnamed row = %v", c.Local)
	}
	if c := p.Changes[2]; c.Local["label"] != "Edited Label" || c.Base["label"] != "Edited" || c.Modified != oldStamp {
		t.Errorf("updated row = %+v", c)
	}
	if c := p.Changes[3]; c.Base["name"] != "Item-gone" || c.Local != nil {
		t.Errorf("deleted row = %+v", c)
	}
}

func TestRowDeletions(t *testing.T) {
	f := newFixture(t, "", nil)
	book := func(fields ...string) string {
		rows := make([]any, len(fields))
		for i, name := range fields {
			rows[i] = map[string]any{"name": name, "fieldname": name}
		}
		return jsonDoc(t, map[string]any{
			"doctype": "DocType", "name": "Book", "module": "Custom", "modified": oldStamp, "fields": rows,
		})
	}
	agent := func(tools ...string) string {
		rows := make([]any, len(tools))
		for i, tool := range tools {
			rows[i] = map[string]any{"tool": tool}
		}
		return jsonDoc(t, map[string]any{
			"doctype": "Flow Agent", "name": "helper", "modified": oldStamp, "tools": rows,
		})
	}
	f.write(map[string]string{
		"custom/doctype/book/book.json":   book("title", "isbn", "pages"),
		"flow/flow_agent/helper.json":     agent("search", "fetch"),
		"custom/doctype/shelf/shelf.json": strings.Replace(book("title"), `"Book"`, `"Shelf"`, 1),
	})
	f.commit("site")
	f.site()
	f.write(map[string]string{
		"custom/doctype/book/book.json":   book("title", "pages"),
		"flow/flow_agent/helper.json":     agent("fetch"),
		"custom/doctype/shelf/shelf.json": strings.Replace(book("title", "width"), `"Book"`, `"Shelf"`, 1),
	})
	f.commit("local")

	p := f.mustLoad()
	wantChanges(t, p,
		"update doctype Book custom/doctype/book/book.json",
		"update doctype Shelf custom/doctype/shelf/shelf.json",
		"update flow_agent helper flow/flow_agent/helper.json")
	if got := p.Changes[0].RowDeletions; !slices.Equal(got, []string{"fields row isbn"}) {
		t.Errorf("Book row deletions = %q", got)
	}
	if got := p.Changes[1].RowDeletions; got != nil {
		t.Errorf("Shelf row deletions = %q", got)
	}
	// Flow rows have no names: the rows past the last kept one are gone.
	if got := p.Changes[2].RowDeletions; !slices.Equal(got, []string{"tools row 2"}) {
		t.Errorf("helper row deletions = %q", got)
	}
	if got := summary(p.Deletions()); !slices.Equal(got, []string{
		"update doctype Book custom/doctype/book/book.json",
		"update flow_agent helper flow/flow_agent/helper.json",
	}) {
		t.Errorf("Deletions = %q", got)
	}
}

func TestOutOfScopeIsExcluded(t *testing.T) {
	f := newFixture(t, "", func(c *site.SiteConfig) { c.Scope.Modules = []string{"Custom"} })
	f.write(map[string]string{
		"custom/server_script/inside.json":  jsonDoc(t, script("inside", oldStamp)),
		"custom/server_script/leaves.json":  jsonDoc(t, script("leaves", oldStamp)),
		"sales/server_script/edited.json":   jsonDoc(t, script("edited", oldStamp)),
		"sales/server_script/deleted.json":  jsonDoc(t, script("deleted", oldStamp)),
		"custom/notification/reminder.json": jsonDoc(t, map[string]any{"name": "reminder", "subject": "a"}),
	})
	f.commit("site")
	f.site()
	f.write(map[string]string{
		"custom/server_script/inside.json":  jsonDoc(t, script("inside", oldStamp, "disabled", 1)),
		"sales/server_script/edited.json":   jsonDoc(t, script("edited", oldStamp, "disabled", 1)),
		"sales/server_script/leaves.json":   jsonDoc(t, script("leaves", oldStamp, "disabled", 1)),
		"custom/notification/reminder.json": jsonDoc(t, map[string]any{"name": "reminder", "subject": "b"}),
	})
	f.remove("sales/server_script/deleted.json", "custom/server_script/leaves.json")
	f.commit("local")

	p := f.mustLoad()
	// Notification is off in a new export's site.toml.
	wantChanges(t, p, "update server_script inside custom/server_script/inside.json")
	want := []string{
		"custom/notification/reminder.json", "sales/server_script/deleted.json",
		"sales/server_script/edited.json", "sales/server_script/leaves.json",
	}
	if !slices.Equal(p.Excluded, want) {
		t.Errorf("Excluded = %q, want %q", p.Excluded, want)
	}
	if got := p.Deletions(); len(got) != 0 {
		t.Errorf("Deletions = %q", summary(got))
	}
}

func TestNoSiteBranchNeedsPull(t *testing.T) {
	f := newFixture(t, "", nil)
	_, err := f.load(f.dir)
	e := wantCode(t, err, errs.CodeNeedsPull)
	if !strings.Contains(e.Hint, "weg remote pull") {
		t.Errorf("hint = %q", e.Hint)
	}
}

func TestRemoteOnlySiteBranchNeedsPull(t *testing.T) {
	f := newFixture(t, "", nil)
	f.git("update-ref", "refs/remotes/origin/"+siteBranch, "HEAD")
	_, err := f.load(f.dir)
	e := wantCode(t, err, errs.CodeNeedsPull)
	if want := "git branch " + siteBranch + " origin/" + siteBranch; !strings.Contains(e.Hint, want) {
		t.Errorf("hint = %q, want it to hold %q", e.Hint, want)
	}
}

func TestPushBaselineStartsThePlan(t *testing.T) {
	f := newFixture(t, "", nil)
	f.write(map[string]string{"custom/server_script/a.json": jsonDoc(t, script("a", oldStamp))})
	f.commit("site")
	f.write(map[string]string{export.PushBaselineFile: f.git("rev-parse", "HEAD")})
	f.write(map[string]string{"custom/server_script/a.json": jsonDoc(t, script("a", oldStamp, "disabled", 1))})
	f.commit("local")

	p := f.mustLoad()
	if p.Branch.Exists || !p.Branch.Baseline || !p.Branch.FromFile {
		t.Errorf("branch = %+v", p.Branch)
	}
	wantChanges(t, p, "update server_script a custom/server_script/a.json")
}

func TestHeadLacksTheTipIsBehind(t *testing.T) {
	f := newFixture(t, "", nil)
	f.write(map[string]string{"custom/server_script/a.json": jsonDoc(t, script("a", oldStamp))})
	f.commit("site")
	f.git("switch", "-q", "-c", siteBranch)
	f.write(map[string]string{"custom/server_script/a.json": jsonDoc(t, script("a", newStamp, "disabled", 1))})
	f.commit("pulled")
	f.git("switch", "-q", "main")
	f.write(map[string]string{"custom/server_script/b.json": jsonDoc(t, script("b", oldStamp))})
	f.commit("local")

	p := f.mustLoad()
	if !p.Behind {
		t.Fatal("Behind = false")
	}
	if err := p.CheckLocal(); err != nil {
		t.Errorf("CheckLocal: %v", err)
	}
	e := wantCode(t, p.Check(), errs.CodeNeedsPull)
	if !strings.Contains(e.Hint, "git merge "+siteBranch) {
		t.Errorf("hint = %q", e.Hint)
	}
}

func TestTeamCopyAheadRefuses(t *testing.T) {
	f := newFixture(t, "", nil)
	f.write(map[string]string{"custom/server_script/a.json": jsonDoc(t, script("a", oldStamp))})
	f.commit("site")
	f.site()
	bare := t.TempDir()
	f.git("init", "-q", "--bare", bare)
	f.git("remote", "add", "origin", bare)
	// A teammate's pull moved the shared site branch on.
	f.git("switch", "-q", "-c", "teammate", siteBranch)
	f.write(map[string]string{"custom/server_script/a.json": jsonDoc(t, script("a", newStamp, "disabled", 1))})
	f.commit("teammate's pull")
	f.git("switch", "-q", "main")
	f.git("-C", bare, "fetch", "-q", f.root, "teammate:"+siteBranch)
	f.git("fetch", "-q", "origin")

	_, err := f.load(f.dir)
	e := wantCode(t, err, errs.CodeSiteBranchBehind)
	if !strings.Contains(e.Message, "origin/"+siteBranch) {
		t.Errorf("message = %q", e.Message)
	}
}

func TestDirtyPushedFileRefuses(t *testing.T) {
	f := newFixture(t, "", nil)
	f.write(map[string]string{"custom/server_script/a.json": jsonDoc(t, script("a", oldStamp))})
	f.commit("site")
	f.site()
	f.write(map[string]string{"custom/server_script/a.json": jsonDoc(t, script("a", oldStamp, "disabled", 1))})
	f.commit("local")
	f.write(map[string]string{"custom/server_script/a.py": "uncommitted()\n"})

	p := f.mustLoad()
	if !slices.Equal(p.Dirty, []string{"custom/server_script/a.py"}) {
		t.Errorf("Dirty = %q", p.Dirty)
	}
	e := wantCode(t, p.Check(), errs.CodeUncommittedChanges)
	if !strings.Contains(e.Message, "custom/server_script/a.py") {
		t.Errorf("message = %q", e.Message)
	}
}

func TestStagedOrMergingRefuses(t *testing.T) {
	setup := func(t *testing.T) *fixture {
		t.Helper()
		f := newFixture(t, "", nil)
		f.write(map[string]string{"custom/server_script/a.json": jsonDoc(t, script("a", oldStamp))})
		f.commit("site")
		f.site()
		f.write(map[string]string{"custom/server_script/a.json": jsonDoc(t, script("a", oldStamp, "disabled", 1))})
		f.commit("local")
		return f
	}
	t.Run("staged", func(t *testing.T) {
		f := setup(t)
		f.write(map[string]string{"notes.txt": "elsewhere\n"})
		f.git("add", "notes.txt")
		p := f.mustLoad()
		if !p.Staged || len(p.Dirty) != 0 {
			t.Errorf("Staged %v, Dirty %q", p.Staged, p.Dirty)
		}
		e := wantCode(t, p.CheckLocal(), errs.CodeUncommittedChanges)
		if !strings.Contains(e.Message, "staged") {
			t.Errorf("message = %q", e.Message)
		}
	})
	t.Run("merging", func(t *testing.T) {
		f := setup(t)
		head := f.git("rev-parse", "HEAD")
		if err := os.WriteFile(filepath.Join(f.root, ".git", "MERGE_HEAD"), []byte(head+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		p := f.mustLoad()
		if !p.Merging {
			t.Error("Merging = false")
		}
		e := wantCode(t, p.Check(), errs.CodeUncommittedChanges)
		if !strings.Contains(e.Message, "merge is in progress") {
			t.Errorf("message = %q", e.Message)
		}
	})
}

func TestInvalidDocumentRefuses(t *testing.T) {
	f := newFixture(t, "", nil)
	f.write(map[string]string{
		"custom/server_script/a.json": jsonDoc(t, script("a", oldStamp)),
		"custom/server_script/b.json": jsonDoc(t, script("b", oldStamp)),
	})
	f.commit("site")
	f.site()
	f.write(map[string]string{
		"custom/server_script/a.json":        `{"name": "a",`,
		"custom/server_script/nameless.json": `{"script_type": "API"}`,
		"custom/server_script/b.json":        jsonDoc(t, script("b", oldStamp, "disabled", 1)),
	})
	f.commit("local")

	p := f.mustLoad()
	// A file that does not read deletes nothing it held.
	wantChanges(t, p, "update server_script b custom/server_script/b.json")
	if len(p.Invalid) != 2 || !strings.Contains(p.Invalid[0], "custom/server_script/a.json") ||
		!strings.Contains(p.Invalid[1], "custom/server_script/nameless.json: it has no name") {
		t.Errorf("Invalid = %q", p.Invalid)
	}
	e := wantCode(t, p.Check(), errs.CodeInvalidDocument)
	if !strings.Contains(e.Message, "nameless.json") {
		t.Errorf("message = %q", e.Message)
	}
}

func TestSubdirectoryExport(t *testing.T) {
	f := newFixture(t, "export", nil)
	f.write(map[string]string{
		"custom/server_script/a.json": jsonDoc(t, script("a", oldStamp)),
		"custom/server_script/a.py":   "a()\n",
	})
	f.write(map[string]string{"../README.md": "the repository around the export\n"})
	f.commit("site")
	f.site()
	f.write(map[string]string{"custom/server_script/a.py": "b()\n", "../README.md": "changed\n"})
	f.commit("local")
	f.write(map[string]string{"../README.md": "dirty, but not the export's\n"})

	p, err := f.load(filepath.Join(f.dir, "custom"))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(p.Dir) != "export" {
		t.Errorf("Dir = %s", p.Dir)
	}
	wantChanges(t, p, "update server_script a custom/server_script/a.json")
	if err := p.Check(); err != nil {
		t.Errorf("Check: %v", err)
	}
	f.write(map[string]string{"custom/server_script/a.py": "dirty()\n"})
	p = f.mustLoad()
	if !slices.Equal(p.Dirty, []string{"custom/server_script/a.py"}) {
		t.Errorf("Dirty = %q", p.Dirty)
	}
}
