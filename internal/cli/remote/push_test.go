package remote

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/remote/pull"
	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/remote/site/sitetest"
	"github.com/gavindsouza/weg/internal/run"
)

const (
	siteBranch = "weg/site/acme"
	calcCode   = "projects/server_script/calc.py"
	calcJSON   = "projects/server_script/calc.json"
	greetCode  = "projects/server_script/greet.py"
)

// fixedNow is the clock of the test Factory.
var fixedNow = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

// fixture is a clone of a fake site holding Server Scripts, which a test
// edits and commits and then pushes or syncs through the commands, from
// inside the export.
type fixture struct {
	t    *testing.T
	site *sitetest.Site
	dir  string
	env  map[string]string
	// base is how many writes the site logged before the command under
	// test.
	base int
}

// cloneScripts clones a fake site holding the Server Scripts named into a
// new export acme, and changes into it.
func cloneScripts(t *testing.T, names ...string) *fixture {
	t.Helper()
	gitEnv(t)
	s := sitetest.New(t)
	for _, name := range names {
		s.Seed("Server Script", name, map[string]any{
			"module": "Projects", "script_type": "API", "api_method": strings.ToLower(name),
			"script": strings.ToLower(name) + " = 1",
		})
	}
	dir := filepath.Join(t.TempDir(), "acme")
	err := pull.Clone(t.Context(), []string{s.URL(), dir}, pull.CloneOptions{
		APIKey: "key", APISecret: "secret", NonInteractive: true, Runner: run.Exec{},
		Exclude: excludeAllBut(site.EntityServerScript),
	})
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	t.Chdir(dir)
	home := t.TempDir()
	return &fixture{t: t, site: s, dir: dir, base: len(s.Writes()), env: map[string]string{
		"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		creds.EnvKeyVar: "key", creds.EnvSecretVar: "secret",
	}}
}

// factory returns a Factory over test streams, the export's environment,
// a fixed clock and the default chatter, and its streams.
func (e *fixture) factory() (*cmdutil.Factory, *iostreams.IOStreams, *bytes.Buffer, *bytes.Buffer) {
	ios, _, out, errOut := iostreams.Test()
	return &cmdutil.Factory{
		IOStreams: ios,
		Runner:    run.Exec{},
		Getenv:    envOf(e.env),
		Now:       func() time.Time { return fixedNow },
		Chatter:   func() cmdutil.Chatter { return cmdutil.Chatter{} },
	}, ios, out, errOut
}

// run runs the remote command args from the export and returns its error,
// stdout and stderr. The site's log counts from here.
func (e *fixture) run(args ...string) (stdout, stderr string, err error) {
	e.t.Helper()
	f, _, out, errOut := e.factory()
	e.base = len(e.site.Writes())
	err = execute(e.t, NewCmdRemote(f), args...)
	return out.String(), errOut.String(), err
}

// git runs git in the export and returns its trimmed output.
func (e *fixture) git(args ...string) string {
	e.t.Helper()
	var out bytes.Buffer
	err := run.Exec{}.Run(e.t.Context(), run.Cmd{Name: "git", Args: args, Dir: e.dir, Stdout: &out, Stderr: &out})
	if err != nil {
		e.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out.String())
	}
	return strings.TrimSpace(out.String())
}

// write writes the export files and commits them when msg is not empty.
func (e *fixture) write(files map[string]string, msg string) {
	e.t.Helper()
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if err := os.WriteFile(filepath.Join(e.dir, p), []byte(files[p]), 0o600); err != nil {
			e.t.Fatal(err)
		}
	}
	if msg != "" {
		e.commit(msg)
	}
}

func (e *fixture) commit(msg string) {
	e.t.Helper()
	e.git("add", "-A")
	e.git("commit", "-q", "-m", msg)
}

// refs returns HEAD and the site branch's tip.
func (e *fixture) refs() (head, tip string) {
	e.t.Helper()
	return e.git("rev-parse", "HEAD"), e.git("rev-parse", siteBranch)
}

// sent returns the document writes the site received from the command
// under test, as "<method> <doctype>/<name>". Clone and pull POST read-only
// method calls, which are left out.
func (e *fixture) sent() []string {
	var out []string
	for _, r := range e.site.Writes()[e.base:] {
		if doc, ok := strings.CutPrefix(r.Path, "/api/resource/"); ok {
			out = append(out, r.Method+" "+doc)
		}
	}
	return out
}

// wantRefused checks that err refuses with code and exit 3.
func wantRefused(t *testing.T, err error, code string) {
	t.Helper()
	var e *errs.Error
	if errs.ExitCode(err) != errs.ExitRefused || !errors.As(err, &e) || e.Code != code {
		t.Fatalf("err = %v (exit %d), want a %s refusal with exit 3", err, errs.ExitCode(err), code)
	}
}

func TestNewCmdPushParsesFlags(t *testing.T) {
	t.Parallel()
	f, _, _ := testFactory(envOf(nil))
	f.Now = func() time.Time { return fixedNow }
	var got *PushOptions
	runF := func(o *PushOptions) error { got = o; return nil }
	if err := execute(t, NewCmdPush(f, runF), "-n", "--allow-delete", "-f", "--jq", ".written"); err != nil {
		t.Fatal(err)
	}
	if !got.DryRun || !got.AllowDelete || !got.Force || got.Output.JQ != ".written" || got.Output.JSON {
		t.Errorf("options %+v, want every flag set", *got)
	}
	if got.IO != f.IOStreams || got.Runner != f.Runner || got.Getenv == nil || got.Chatter == nil ||
		got.Now() != fixedNow {
		t.Errorf("options do not carry the Factory's streams, runner, environment, clock and chatter: %+v", *got)
	}
	if err := execute(t, NewCmdPush(f, runF), "--json"); err != nil || !got.Output.JSON || got.DryRun {
		t.Errorf("push --json: %+v, %v", *got, err)
	}
}

// The legacy -a/--all and -u/--uncommitted are gone.
func TestNewCmdPushDropsLegacyFlags(t *testing.T) {
	t.Parallel()
	f, _, _ := testFactory(envOf(nil))
	runF := func(*PushOptions) error { return nil }
	for _, gone := range []string{"--all", "-a", "--uncommitted", "-u"} {
		if err := execute(t, NewCmdPush(f, runF), gone); err == nil {
			t.Errorf("push %s parsed; the flag is gone", gone)
		}
	}
}

// A push of a committed deletion off a terminal without --allow-delete is
// refused before anything is written; with the flag the delete is sent.
func TestPushDeletionOffATerminal(t *testing.T) {
	e := cloneScripts(t, "calc")
	if err := os.Remove(filepath.Join(e.dir, calcJSON)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(e.dir, calcCode)); err != nil {
		t.Fatal(err)
	}
	e.commit("delete calc")
	head, tip := e.refs()

	stdout, stderr, err := e.run("push")
	wantRefused(t, err, errs.CodeNeedsConfirmation)
	if got := e.site.Writes()[e.base:]; len(got) != 0 {
		t.Errorf("the site received %d writes, want none: %+v", len(got), got)
	}
	if gotHead, gotTip := e.refs(); gotHead != head || gotTip != tip {
		t.Errorf("refs moved to %s, %s", gotHead, gotTip)
	}
	if stdout != "" || !strings.Contains(stderr, "Server Script calc") {
		t.Errorf("stdout %q, stderr %q; want no data and the deletion named on stderr", stdout, stderr)
	}

	stdout, stderr, err = e.run("push", "--allow-delete")
	if err != nil {
		t.Fatalf("push --allow-delete: %v\n%s", err, stderr)
	}
	if got := e.sent(); !slices.Equal(got, []string{"DELETE Server Script/calc"}) {
		t.Errorf("writes %q, want the delete of calc", got)
	}
	if stdout != "deleted Server Script calc\n" {
		t.Errorf("stdout %q", stdout)
	}
}

// In a terminal the push asks before it deletes, on stderr, and a yes
// sends the delete.
func TestPushConfirmsADeletionInATerminal(t *testing.T) {
	e := cloneScripts(t, "calc")
	for _, p := range []string{calcJSON, calcCode} {
		if err := os.Remove(filepath.Join(e.dir, p)); err != nil {
			t.Fatal(err)
		}
	}
	e.commit("delete calc")
	f, ios, out, errOut := e.factory()
	ios.SetStdinTTY(true)
	ios.SetStdoutTTY(true)
	ios.In = strings.NewReader("y\n")
	e.base = len(e.site.Writes())
	if err := execute(t, NewCmdPush(f, nil)); err != nil {
		t.Fatalf("push: %v\n%s", err, errOut)
	}
	if got := e.sent(); !slices.Equal(got, []string{"DELETE Server Script/calc"}) {
		t.Errorf("writes %q, want the delete of calc", got)
	}
	asked := strings.Contains(errOut.String(), "Delete 1 document or row from")
	if !asked || out.String() != "deleted Server Script calc\n" {
		t.Errorf("stdout %q, stderr %q; want the question on stderr and the result on stdout", out, errOut)
	}
}

// push --json prints one JSON object with the documented keys, and with
// nothing wrong stderr stays empty.
func TestPushJSON(t *testing.T) {
	e := cloneScripts(t, "calc")
	e.write(map[string]string{calcCode: "x = 2\n"}, "edit calc")

	stdout, stderr, err := e.run("push", "--json")
	if err != nil {
		t.Fatalf("push --json: %v\n%s", err, stderr)
	}
	if stderr != "" {
		t.Errorf("stderr %q, want nothing", stderr)
	}
	var got map[string]json.RawMessage
	dec := json.NewDecoder(strings.NewReader(stdout))
	if decErr := dec.Decode(&got); decErr != nil {
		t.Fatalf("stdout is not a JSON object: %v\n%s", decErr, stdout)
	}
	if dec.More() {
		t.Errorf("stdout holds more than one JSON value:\n%s", stdout)
	}
	want := []string{
		"declined", "dry_run", "excluded", "failed", "planned", "rewritten", "site", "site_branch",
		"site_tip", "skipped", "unsent", "written",
	}
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, want) {
		t.Errorf("keys %q, want %q", keys, want)
	}
	var written []map[string]string
	if json.Unmarshal(got["written"], &written) != nil || len(written) != 1 ||
		written[0]["name"] != "calc" || written[0]["action"] != "update" {
		t.Errorf("written %s, want the update of calc", got["written"])
	}

	stdout, _, err = e.run("push", "--jq", ".written | length")
	if err != nil || stdout != "0\n" {
		t.Errorf("push --jq after the push: %q, %v; want nothing written", stdout, err)
	}
}

// A push that stops partway prints the exact summary on stdout and exits 1.
func TestPushPartialFailureSummary(t *testing.T) {
	e := cloneScripts(t, "A", "B", "C")
	e.write(map[string]string{
		"projects/server_script/a.py": "A = 2\n", "projects/server_script/b.py": "B = 2\n",
		"projects/server_script/c.py": "C = 2\n",
	}, "edit A, B and C")
	e.site.FailOn(http.MethodPut, "Server Script", "B", http.StatusExpectationFailed,
		"ValidationError", "B is not a valid script")

	stdout, stderr, err := e.run("push")
	var ee *errs.Error
	if errs.ExitCode(err) != errs.ExitFailure || !errors.As(err, &ee) || ee.Code != errs.CodePushIncomplete {
		t.Fatalf("err %v (exit %d), want push_incomplete with exit 1", err, errs.ExitCode(err))
	}
	want := "updated  Server Script A\nfailed   Server Script B: B is not a valid script\nnot sent Server Script C\n"
	if stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", stdout, want)
	}
	if !strings.Contains(stderr, "Pushing 3 documents to") {
		t.Errorf("stderr %q, want the progress", stderr)
	}
	if got := e.sent(); !slices.Equal(got, []string{"PUT Server Script/A", "PUT Server Script/B"}) {
		t.Errorf("writes %q, want A and the refused B", got)
	}
}

// A push with nothing to send says so on stderr and prints no data.
func TestPushNothingToPush(t *testing.T) {
	e := cloneScripts(t, "calc")
	stdout, stderr, err := e.run("push")
	if err != nil || stdout != "" || !strings.Contains(stderr, "Nothing to push") {
		t.Errorf("push: %v, stdout %q, stderr %q", err, stdout, stderr)
	}
	if got := e.sent(); len(got) != 0 {
		t.Errorf("writes %q, want none", got)
	}
}
