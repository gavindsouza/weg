package pull

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	remote "github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/run"
)

// argvRecorder runs real git and records the argv of every command it runs.
type argvRecorder struct {
	run.Runner
	argv []string
}

func (r *argvRecorder) Run(ctx context.Context, c run.Cmd) error {
	r.argv = append(r.argv, strings.Join(append([]string{c.Name}, c.Args...), " "))
	return r.Runner.Run(ctx, c)
}

func (r *argvRecorder) Output(ctx context.Context, c run.Cmd) ([]byte, error) {
	r.argv = append(r.argv, strings.Join(append([]string{c.Name}, c.Args...), " "))
	return r.Runner.Output(ctx, c)
}

func (r *argvRecorder) Stream(ctx context.Context, c run.Cmd) (run.Stream, error) {
	r.argv = append(r.argv, strings.Join(append([]string{c.Name}, c.Args...), " "))
	return r.Runner.Stream(ctx, c)
}

// serveClone answers what a clone and a pull read besides the history: the
// ping, the Frappe version, installed apps, modules and the Server Script
// list (the only entity type the clone keeps). The rest goes to site.
func serveClone(site *fakeHistorySite, scripts func() []map[string]any) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(v any) {
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(v); err != nil {
				site.t.Errorf("encode the reply: %v", err)
			}
		}
		switch r.URL.Path {
		case "/api/method/frappe.ping":
			reply(map[string]any{"message": "pong"})
		case "/api/method/frappe.utils.change_log.get_versions":
			reply(map[string]any{"message": map[string]any{"frappe": map[string]any{"version": "15.1.0"}}})
		case "/api/method/frappe.client.get_list":
			reply(map[string]any{"message": []any{map[string]any{"app_name": "frappe", "app_version": "15.1.0"}}})
		case "/api/resource/Module Def":
			mod := map[string]any{"name": "Projects", "app_name": "frappe", "module_name": "Projects"}
			reply(map[string]any{"data": []any{mod}})
		case "/api/resource/Server Script":
			reply(map[string]any{"data": scripts()})
		default:
			site.handle(w, r)
		}
	}))
	site.t.Cleanup(srv.Close)
	return srv
}

// cloneExcludes keeps only Server Scripts, the one entity type serveClone
// lists.
const cloneExcludes = "doctype,custom_field,property_setter,client_script,report," +
	"print_format,workflow,notification,workspace,letter_head"

// sequence is a clone and a pull of one fake site, run through real git
// that records every command.
type sequence struct {
	t      *testing.T
	site   *fakeHistorySite
	srv    *httptest.Server
	dir    string
	git    *argvRecorder
	calc   map[string]any
	berlin *time.Location
	// subs are the old/new pairs that make the recorded text stable.
	subs []string
}

// newSequence serves a site with one Server Script, Calc, and one Version
// of it, by Alice; git reads no configuration of this machine.
func newSequence(t *testing.T) *sequence {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	site := newFakeHistorySite(t)
	site.users = map[string]string{"alice@example.com": "Alice", "bob@example.com": "Bob", "carol@example.com": "Carol"}
	calc := map[string]any{
		"doctype": "Server Script", "name": "Calc", "module": "Projects",
		"script_type": "API", "api_method": "calc", "script": "x = 2",
		"owner": "carol@example.com", "creation": "2025-03-01 08:00:00.000000",
	}
	site.docs = map[string]map[string]any{"Server Script/Calc": calc}
	site.versions = []remote.VersionRecord{{
		Name: "v1", RefDoctype: "Server Script", Docname: "Calc",
		Owner: "alice@example.com", Creation: "2025-03-01 09:00:00.000000",
		Data: `{"changed":[["script","x = 1","x = 2"]]}`,
	}}
	srv := serveClone(site, func() []map[string]any {
		return []map[string]any{{"name": "Calc"}}
	})
	dir := filepath.Join(t.TempDir(), "site")
	return &sequence{
		t: t, site: site, srv: srv, dir: dir, calc: calc, berlin: berlin,
		git: &argvRecorder{Runner: run.Exec{}},
		// The replay's scratch ref is named after this process.
		subs: []string{
			srv.URL, "<url>", dir, "<dir>",
			"refs/weg/replay/" + fmt.Sprint(os.Getpid()), "refs/weg/replay/<pid>",
		},
	}
}

// clone clones the site into s.dir and returns the git commands it ran and
// the events it reported. HEAD afterwards reads as <clone-head>.
func (s *sequence) clone(opts CloneOptions) (argv []string, events *recorder) {
	s.t.Helper()
	events = &recorder{}
	opts.APIKey, opts.APISecret, opts.NonInteractive = "key", "secret", true
	opts.Exclude, opts.Events, opts.Runner = cloneExcludes, events, s.git
	if err := Clone(s.t.Context(), []string{s.srv.URL, s.dir}, opts); err != nil {
		s.t.Fatalf("clone: %v", err)
	}
	argv, s.git.argv = s.git.argv, nil
	s.subs = append(s.subs, gitRun(s.t, s.dir, "rev-parse", "HEAD"), "<clone-head>")
	return argv, events
}

// change has Bob edit the script on the site now.
func (s *sequence) change() {
	s.t.Helper()
	when := time.Now().In(s.berlin)
	s.site.docs["Server Script/Calc"] = copyDoc(s.calc, "script", "x = 3")
	s.site.versions = append(s.site.versions, remote.VersionRecord{
		Name: "v2", RefDoctype: "Server Script", Docname: "Calc",
		Owner: "bob@example.com", Creation: when.Format("2006-01-02 15:04:05.000000"),
		Data: `{"changed":[["script","x = 2","x = 3"]]}`,
	})
}

// pull pulls in s.dir and returns the git commands it ran and the events it
// reported. HEAD afterwards reads as <pull-head>.
func (s *sequence) pull(opts PullOptions) (argv []string, events *recorder) {
	s.t.Helper()
	s.t.Chdir(s.dir)
	events = &recorder{}
	opts.Events, opts.Runner = events, s.git
	if _, err := Pull(s.t.Context(), opts); err != nil {
		s.t.Fatalf("pull: %v", err)
	}
	argv, s.git.argv = s.git.argv, nil
	s.subs = append(s.subs, gitRun(s.t, s.dir, "rev-parse", "HEAD"), "<pull-head>")
	return argv, events
}

// check compares recorded lines, made stable, with want.
func (s *sequence) check(what string, got, want []string) {
	s.t.Helper()
	stable := strings.NewReplacer(s.subs...)
	for i := range got {
		got[i] = stable.Replace(got[i])
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		s.t.Errorf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// lines renders events as "<kind> <text>", with " =N" after a count.
func lines(rec *recorder) []string {
	out := make([]string, 0, len(rec.events))
	for _, ev := range rec.events {
		text := fmt.Sprintf("%d %s", ev.Kind, ev.Text)
		if ev.Kind == EventCount {
			text += fmt.Sprintf(" =%d", ev.N)
		}
		out = append(out, text)
	}
	return out
}

// A history clone, a change on the site and a history pull run exactly
// these git commands, in this order, and report exactly these events.
func TestCloneAndPullCommandSequence(t *testing.T) {
	s := newSequence(t)
	cloneArgv, cloneEvents := s.clone(CloneOptions{})
	s.change()
	pullArgv, pullEvents := s.pull(PullOptions{})
	logReplay(t, s.dir, "")

	s.check("clone git commands", cloneArgv, wantCloneArgv)
	s.check("pull git commands", pullArgv, wantPullArgv)
	s.check("clone events", lines(cloneEvents), wantCloneEvents)
	s.check("pull events", lines(pullEvents), wantPullEvents)
}

// A clone without history and a pull with a message (one snapshot commit
// each) run exactly these git commands and report exactly these events.
// They read the site's time zone too: the last_sync they record is a time
// the site gives, read in its zone.
func TestSnapshotCloneAndPullCommandSequence(t *testing.T) {
	s := newSequence(t)
	cloneArgv, cloneEvents := s.clone(CloneOptions{NoHistory: true})
	s.change()
	pullArgv, pullEvents := s.pull(PullOptions{Message: "sync from the site"})

	s.check("clone git commands", cloneArgv, []string{
		"git init",
		"git check-ref-format --branch weg/site/site",
		"git rev-parse --show-prefix",
		"git config -z --get-regexp " + replayConfigKeys,
		"git var GIT_COMMITTER_IDENT",
		"git var GIT_AUTHOR_IDENT",
		"git fast-import --done --quiet --force --date-format=raw",
		"git rev-parse --verify --quiet refs/weg/replay/<pid>^{commit}",
		"git rev-parse --show-object-format",
		"git update-ref -m weg: replay 1 commits refs/heads/weg/site/site <clone-head> " + zeroOID,
		"git update-ref -d refs/weg/replay/<pid>",
		"git rev-parse --verify --quiet HEAD^{commit}",
		"git merge --quiet --no-edit --no-verify --no-gpg-sign --no-autostash --ff-only refs/heads/weg/site/site",
	})
	s.check("pull git commands", pullArgv, []string{
		"git check-ref-format --branch weg/site/site",
		"git symbolic-ref --quiet HEAD",
		"git for-each-ref --format=%(refname)%00%(objectname) refs/remotes/*/weg/site/site",
		"git rev-parse --verify --quiet refs/heads/weg/site/site^{commit}",
		"git ls-tree -r -z <clone-head>",
		"git cat-file --batch",
		// modules.txt and site.toml at the site branch's start.
		"git cat-file --batch",
		"git rev-parse --verify --quiet HEAD^{commit}",
		"git diff --name-only -z --relative HEAD -- .",
		"git diff --name-only -z --relative <clone-head> HEAD -- .",
		"git rev-parse --show-prefix",
		"git config -z --get-regexp " + replayConfigKeys,
		"git var GIT_COMMITTER_IDENT",
		"git ls-tree -r -z <clone-head>",
		"git cat-file --batch",
		"git var GIT_AUTHOR_IDENT",
		"git fast-import --done --quiet --force --date-format=raw",
		"git rev-parse --verify --quiet refs/weg/replay/<pid>^{commit}",
		"git rev-parse --verify --quiet HEAD^{commit}",
		"git merge-base --is-ancestor <pull-head> <clone-head>",
		"git diff --name-only -z --relative <clone-head>...<pull-head> -- .",
		"git rev-parse --show-toplevel --show-prefix",
		"git status --porcelain=v1 -z --untracked-files=all --no-renames -- .weg/site.toml " + calcCode,
		"git merge-base --is-ancestor <clone-head> <pull-head>",
		"git update-ref -m weg: replay 1 commits refs/heads/weg/site/site <pull-head> <clone-head>",
		"git update-ref -d refs/weg/replay/<pid>",
		"git rev-parse --verify --quiet HEAD^{commit}",
		"git merge --quiet --no-edit --no-verify --no-gpg-sign --no-autostash --ff refs/heads/weg/site/site",
	})
	s.check("clone events", lines(cloneEvents), []string{
		"1 Connecting to <url>...\n",
		"0 Connected",
		"0 Frappe version: 15.1.0",
		"0 Initializing git repository...",
		"0 Fetching customizations...",
		"0 Site time zone: Europe/Berlin",
		"0 Creating initial commit...",
		"0 ",
		"0 Cloned to <dir>/",
		"0 ",
		"0   Entities: 1",
		"0   Modules:  1",
		"0 ",
		"0 Next steps:",
		"0   cd <dir>",
		"0   weg remote status       # Check sync state",
		"0   weg remote push         # Push local changes",
	})
	s.check("pull events", lines(pullEvents), []string{
		"1 Connecting to <url>...\n",
		"0 Connected",
		"0 Fetching customizations...",
		"0 Site time zone: Europe/Berlin",
		"1 Updating 1 entities...\n",
		"0 Changes committed",
	})
}

// wantCloneArgv checks the site branch's name, reads the export's prefix,
// the config and the identities the commits need, streams Carol's create
// of Calc, the one Version as Alice's commit and the reconcile commit into
// fast-import on a scratch ref, creates the site branch at its tip and
// checks it out on the unborn branch. Nothing touches the index or the working tree before that merge,
// and no git add or git commit runs: the reconcile commit is built from the
// fetch.
var wantCloneArgv = []string{
	"git init",
	"git check-ref-format --branch weg/site/site",
	"git rev-parse --show-prefix",
	"git config -z --get-regexp " + replayConfigKeys,
	"git var GIT_COMMITTER_IDENT",
	"git var GIT_AUTHOR_IDENT",
	"git fast-import --done --quiet --force --date-format=raw",
	"git var GIT_AUTHOR_IDENT",
	"git var GIT_AUTHOR_IDENT",
	"git rev-parse --verify --quiet refs/weg/replay/<pid>^{commit}",
	"git rev-parse --show-object-format",
	"git update-ref -m weg: replay 3 commits refs/heads/weg/site/site <clone-head> " + zeroOID,
	"git update-ref -d refs/weg/replay/<pid>",
	"git rev-parse --verify --quiet HEAD^{commit}",
	"git merge --quiet --no-edit --no-verify --no-gpg-sign --no-autostash --ff-only refs/heads/weg/site/site",
}

// wantPullArgv lists the team's copies of the site branch (none here),
// finds the site branch's tip, reads the local work since it
// and the export at it, reads what the replay needs and the tip's tree,
// streams Bob's change and the reconcile commit into fast-import, checks
// the paths the pull changes for uncommitted changes, moves the site branch
// from the clone's tip and merges it in, a fast-forward here.
var wantPullArgv = []string{
	"git check-ref-format --branch weg/site/site",
	"git symbolic-ref --quiet HEAD",
	"git for-each-ref --format=%(refname)%00%(objectname) refs/remotes/*/weg/site/site",
	"git rev-parse --verify --quiet refs/heads/weg/site/site^{commit}",
	"git rev-parse --verify --quiet HEAD^{commit}",
	"git diff --name-only -z --relative HEAD -- .",
	"git diff --name-only -z --relative <clone-head> HEAD -- .",
	"git ls-tree -r -z <clone-head>",
	"git cat-file --batch",
	// modules.txt and site.toml at the site branch's start.
	"git cat-file --batch",
	"git rev-parse --show-prefix",
	"git config -z --get-regexp " + replayConfigKeys,
	"git var GIT_COMMITTER_IDENT",
	"git ls-tree -r -z <clone-head>",
	"git cat-file --batch",
	"git var GIT_AUTHOR_IDENT",
	"git fast-import --done --quiet --force --date-format=raw",
	"git var GIT_AUTHOR_IDENT",
	"git rev-parse --verify --quiet refs/weg/replay/<pid>^{commit}",
	"git rev-parse --verify --quiet HEAD^{commit}",
	"git merge-base --is-ancestor <pull-head> <clone-head>",
	"git diff --name-only -z --relative <clone-head>...<pull-head> -- .",
	"git rev-parse --show-toplevel --show-prefix",
	"git status --porcelain=v1 -z --untracked-files=all --no-renames -- .weg/site.toml " + calcCode,
	"git merge-base --is-ancestor <clone-head> <pull-head>",
	"git update-ref -m weg: replay 2 commits refs/heads/weg/site/site <pull-head> <clone-head>",
	"git update-ref -d refs/weg/replay/<pid>",
	"git rev-parse --verify --quiet HEAD^{commit}",
	"git merge --quiet --no-edit --no-verify --no-gpg-sign --no-autostash --ff refs/heads/weg/site/site",
}

// zeroOID is the all-zero object ID that makes git update-ref create a ref.
const zeroOID = "0000000000000000000000000000000000000000"

// replayConfigKeys is the pattern of the commit config the replay reads.
const replayConfigKeys = `^(commit\.cleanup|core\.commentchar|core\.commentstring|i18n\.commitencoding|core\.filemode)$`

// The event lines are what lines renders.
var wantCloneEvents = []string{
	"1 Connecting to <url>...\n",
	"0 Connected",
	"0 Frappe version: 15.1.0",
	"0 Initializing git repository...",
	"0 Fetching customizations...",
	"0 Site time zone: Europe/Berlin",
	"0 Fetching version history...",
	"4 fetched version records =1",
	"0 Reconstructing history...",
	"0 Fetching user information...",
	"0 Reconstructed 2 commits from version history",
	"0 ",
	"0 Cloned to <dir>/",
	"0 ",
	"0   Entities: 1",
	"0   Modules:  1",
	"0 ",
	"0 Next steps:",
	"0   cd <dir>",
	"0   weg remote status       # Check sync state",
	"0   weg remote push         # Push local changes",
}

var wantPullEvents = []string{
	"1 Connecting to <url>...\n",
	"0 Connected",
	"0 Fetching customizations...",
	"0 Site time zone: Europe/Berlin",
	"0 Fetching version history...",
	"4 fetched version records =1",
	"0 Reconstructing history...",
	"0 Fetching user information...",
	"0 Reconstructed 1 commits from version history",
}
