package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/creds"
)

// The documented shape of status --json: the key set of the object and of
// each nested object. docs/push.md documents the same names.
var (
	statusKeys       = []string{"ahead", "behind", "credentials", "dirty", "excluded", "site", "site_branch", "unpushed"}
	statusSiteKeys   = []string{"apps", "cloned_at", "entity_types", "frappe_version", "last_sync", "name", "scope", "url"}
	statusBranchKeys = []string{"exists", "name", "tip"}
	statusEntityKeys = []string{"enabled", "label", "type"}
	statusItemKeys   = []string{"action", "doctype", "name", "path", "type"}
	statusDirtyKeys  = []string{"path", "state"}
	statusCredKeys   = []string{"host", "source"} // and path when a file or the keyring holds the credential
)

func keysOf(t *testing.T, v any) []string {
	t.Helper()
	return slices.Sorted(maps.Keys(obj(t, v)))
}

// obj and arr assert the JSON kind of v.
func obj(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%v is not an object", v)
	}
	return m
}

func arr(t *testing.T, v any) []any {
	t.Helper()
	a, ok := v.([]any)
	if !ok {
		t.Fatalf("%v is not a list", v)
	}
	return a
}

func wantKeys(t *testing.T, what string, got any, want []string) {
	t.Helper()
	if keys := keysOf(t, got); !slices.Equal(keys, want) {
		t.Errorf("%s keys = %q, want %q", what, keys, want)
	}
}

func statusJSON(t *testing.T, e *fixture) map[string]any {
	t.Helper()
	stdout, stderr, err := e.run("status", "--json")
	if err != nil {
		t.Fatalf("status --json: %v\nstderr:\n%s", err, stderr)
	}
	if stderr != "" {
		t.Errorf("status --json wrote to stderr: %q", stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	return got
}

func TestStatusJSONShape(t *testing.T) {
	e := cloneScripts(t, "calc", "Greet")
	e.write(map[string]string{greetCode: "greet = 2\n"}, "edit greet")
	e.write(map[string]string{calcCode: "x = 9\n"}, "")
	e.write(map[string]string{"projects/stray.txt": "x\n"}, "")

	got := statusJSON(t, e)
	wantKeys(t, "status", got, statusKeys)
	site := obj(t, got["site"])
	wantKeys(t, "site", site, statusSiteKeys)
	wantKeys(t, "site_branch", got["site_branch"], statusBranchKeys)
	cred := obj(t, got["credentials"])
	delete(cred, "path")
	wantKeys(t, "credentials", cred, statusCredKeys)
	for _, list := range []string{"apps", "scope", "entity_types"} {
		if _, ok := site[list].([]any); !ok {
			t.Errorf("site.%s = %v, want a list", list, site[list])
		}
	}
	wantKeys(t, "entity type", arr(t, site["entity_types"])[0], statusEntityKeys)
	unpushed := arr(t, got["unpushed"])
	if len(unpushed) != 1 {
		t.Fatalf("unpushed = %v, want the one edited document", unpushed)
	}
	wantKeys(t, "unpushed item", unpushed[0], statusItemKeys)
	item := obj(t, unpushed[0])
	if item["action"] != "update" || item["doctype"] != "Server Script" || item["name"] != "Greet" {
		t.Errorf("unpushed item = %v", item)
	}
	if _, ok := got["excluded"].([]any); !ok {
		t.Errorf("excluded = %v, want a list", got["excluded"])
	}
	dirty := arr(t, got["dirty"])
	if len(dirty) != 2 {
		t.Fatalf("dirty = %v, want an untracked and a modified file", dirty)
	}
	wantKeys(t, "dirty entry", dirty[0], statusDirtyKeys)
	if _, has := got["unpushed_error"]; has {
		t.Errorf("unpushed_error present beside a list of unpushed documents")
	}
}

func TestStatusJSONListsAreNeverNull(t *testing.T) {
	e := cloneScripts(t, "calc")
	got := statusJSON(t, e)
	for _, key := range []string{"unpushed", "excluded", "dirty"} {
		if l, ok := got[key].([]any); !ok || len(l) != 0 {
			t.Errorf("%s = %v, want []", key, got[key])
		}
	}
}

func TestStatusUnpushedErrorWithoutASiteBranch(t *testing.T) {
	e := cloneScripts(t, "calc")
	e.git("branch", "-D", siteBranch)
	if err := os.Remove(filepath.Join(e.dir, ".weg", "last_push_commit")); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	got := statusJSON(t, e)
	if got["unpushed"] != nil {
		t.Errorf("unpushed = %v, want null", got["unpushed"])
	}
	if msg, _ := got["unpushed_error"].(string); !strings.Contains(msg, siteBranch) {
		t.Errorf("unpushed_error = %q, want the site branch named", msg)
	}
	if b := obj(t, got["site_branch"]); b["exists"] != false || b["tip"] != "" {
		t.Errorf("site_branch = %v, want it missing", b)
	}
}

// The secret appears in neither format, whether it comes from the
// environment or from the export's credentials file.
func TestStatusShowsNoSecret(t *testing.T) {
	const secret = "S3CR3T-x"
	e := cloneScripts(t, "calc")
	if err := creds.ForEnv(envOf(nil), nil).SaveExport(e.dir, "key", creds.Secret(secret)); err != nil {
		t.Fatal(err)
	}
	for _, env := range []map[string]string{
		{creds.EnvKeyVar: "key", creds.EnvSecretVar: secret},
		{},
	} {
		e.env = map[string]string{"HOME": e.env["HOME"], "XDG_CONFIG_HOME": e.env["XDG_CONFIG_HOME"]}
		maps.Copy(e.env, env)
		for _, args := range [][]string{{"status"}, {"status", "--json"}, {"info"}} {
			stdout, stderr, err := e.run(args...)
			if err != nil {
				t.Fatalf("%v: %v", args, err)
			}
			if strings.Contains(stdout+stderr, secret) {
				t.Errorf("%v with env %v printed the secret:\n%s%s", args, env, stdout, stderr)
			}
		}
	}
}

func TestStatusAheadAndBehind(t *testing.T) {
	e := cloneScripts(t, "calc")
	if got := statusJSON(t, e); got["ahead"] != 0.0 || got["behind"] != 0.0 {
		t.Fatalf("after the clone ahead %v behind %v, want 0 0", got["ahead"], got["behind"])
	}
	e.write(map[string]string{calcCode: "x = 5\n"}, "local edit")
	got := statusJSON(t, e)
	if got["ahead"] != 1.0 || got["behind"] != 0.0 {
		t.Errorf("one local commit: ahead %v behind %v, want 1 0", got["ahead"], got["behind"])
	}
	tip := fmt.Sprint(obj(t, got["site_branch"])["tip"])
	tree := e.git("rev-parse", siteBranch+"^{tree}")
	next := e.git("commit-tree", "-p", tip, "-m", "site", tree)
	e.git("update-ref", "refs/heads/"+siteBranch, next)
	got = statusJSON(t, e)
	if got["ahead"] != 1.0 || got["behind"] != 1.0 {
		t.Errorf("a site commit too: ahead %v behind %v, want 1 1", got["ahead"], got["behind"])
	}
}

func TestStatusDirtyStates(t *testing.T) {
	e := cloneScripts(t, "calc")
	e.write(map[string]string{calcCode: "x = 7\n", "projects/new.txt": "n\n"}, "")
	got := statusJSON(t, e)
	states := map[string]string{}
	for _, d := range arr(t, got["dirty"]) {
		m := obj(t, d)
		states[fmt.Sprint(m["path"])] = fmt.Sprint(m["state"])
	}
	want := map[string]string{calcCode: "modified", "projects/new.txt": "untracked"}
	if !maps.Equal(states, want) {
		t.Errorf("dirty = %v, want %v", states, want)
	}
	stdout, _, err := e.run("status")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"  modified: " + calcCode, "  untracked: projects/new.txt"} {
		if !strings.Contains(stdout, line+"\n") {
			t.Errorf("text status lacks %q:\n%s", line, stdout)
		}
	}
}

func TestStatusTextAndInfoAlias(t *testing.T) {
	e := cloneScripts(t, "calc", "Greet")
	e.write(map[string]string{greetCode: "greet = 2\n"}, "edit greet")
	stdout, stderr, err := e.run("status")
	if err != nil || stderr != "" {
		t.Fatalf("status: %v, stderr %q", err, stderr)
	}
	for _, want := range []string{
		"Remote site: " + e.site.URL() + "\n", "Last sync:   ", "Credentials: ",
		"Site branch: weg/site/acme (1 ahead, 0 behind)\n", "  update Server Script Greet\n",
		"  Frappe:   ", "  Entity types:\n", "    + Server Scripts\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("status lacks %q:\n%s", want, stdout)
		}
	}
	if info, _, err := e.run("info"); err != nil || info != stdout {
		t.Errorf("info = %q, %v; want the output of status", info, err)
	}
}

func TestStatusJQ(t *testing.T) {
	e := cloneScripts(t, "calc")
	stdout, stderr, err := e.run("status", "--jq", ".site.url")
	if err != nil || stderr != "" {
		t.Fatalf("status --jq: %v, stderr %q", err, stderr)
	}
	if want := e.site.URL(); strings.TrimSpace(stdout) != want && strings.TrimSpace(stdout) != `"`+want+`"` {
		t.Errorf("--jq .site.url = %q, want the URL", stdout)
	}
}

// Status never contacts the site.
func TestStatusSendsNoRequest(t *testing.T) {
	e := cloneScripts(t, "calc")
	before := len(e.site.Requests())
	for _, args := range [][]string{{"status"}, {"status", "--json"}} {
		if _, _, err := e.run(args...); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.site.Requests()[before:]; len(got) != 0 {
		t.Errorf("status sent %d requests to the site: %v", len(got), got)
	}
}

func TestStatusOutsideAnExport(t *testing.T) {
	gitEnv(t)
	t.Chdir(t.TempDir())
	f, _, _ := testFactory(envOf(nil))
	if err := execute(t, NewCmdStatus(f, nil)); err == nil {
		t.Error("status outside an export succeeded")
	}
}

func TestNewCmdStatusParsesFlags(t *testing.T) {
	t.Parallel()
	f, _, _ := testFactory(envOf(nil))
	var got *StatusOptions
	cmd := NewCmdStatus(f, func(o *StatusOptions) error { got = o; return nil })
	if err := execute(t, cmd, "--jq", ".site"); err != nil {
		t.Fatal(err)
	}
	if got.Output.JQ != ".site" || got.IO != f.IOStreams || got.Runner != f.Runner {
		t.Errorf("options %+v", *got)
	}
	if err := execute(t, NewCmdStatus(f, nil), "--remote"); err == nil {
		t.Error("--remote parsed; the flag is gone")
	}
}
