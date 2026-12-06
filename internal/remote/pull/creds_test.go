package pull

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/errs"
)

// trapKeyring counts the calls that reach it and fails each one.
type trapKeyring struct{ calls atomic.Int32 }

func (k *trapKeyring) Get(string, string) (string, error) {
	k.calls.Add(1)
	return "", os.ErrPermission
}

func (k *trapKeyring) Set(string, string, string) error {
	k.calls.Add(1)
	return os.ErrPermission
}

func (k *trapKeyring) Delete(string, string) error {
	k.calls.Add(1)
	return os.ErrPermission
}

// writeGlobalCreds writes the credentials file in configDir.
func writeGlobalCreds(t *testing.T, configDir, content string) {
	t.Helper()
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "credentials.toml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A headless clone of a site whose credentials file says its secret is in
// the keyring refuses before it creates anything, without calling the
// keyring.
func TestCloneRefusesKeyringRecordHeadless(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	writeGlobalCreds(t, configDir, "[site.\"127.0.0.1\"]\nstore = \"keyring\"\n")
	ring := &trapKeyring{}
	env := map[string]string{"CI": "1", "DBUS_SESSION_BUS_ADDRESS": "unix:path=/nonexistent", "DISPLAY": ":0"}
	m := creds.New(creds.Options{
		Getenv: func(k string) string { return env[k] }, GOOS: "linux",
		ConfigDir: configDir, Keyring: ring,
	})
	target := filepath.Join(root, "site")

	err := Clone(t.Context(), []string{"http://127.0.0.1:1/", target}, CloneOptions{NonInteractive: true, Creds: m})

	wantCode(t, err, errs.CodeKeyringUnavailable, errs.ExitRefused)
	if n := ring.calls.Load(); n != 0 {
		t.Errorf("the keyring was called %d times", n)
	}
	if _, serr := os.Stat(target); !os.IsNotExist(serr) {
		t.Errorf("the clone left %s behind (stat: %v)", target, serr)
	}
}

// prePhaseCredentials is the global credentials file as the previous phase
// writes it for the fake site's host: no store key.
const prePhaseCredentials = "[site]\n" +
	"  [site.\"127.0.0.1\"]\n" +
	"    api_key = \"key\"\n" +
	"    api_secret = \"secret\"\n" +
	"    username = \"\"\n" +
	"    password = \"\"\n"

// A pull in an export without its own credentials reads the site's entry
// from a credentials file written before stores existed; without that file
// it stops with no_credentials.
func TestPullReadsPrePhaseCredentialsFile(t *testing.T) {
	s := newSequence(t)
	s.clone(CloneOptions{})
	if err := os.Remove(filepath.Join(s.dir, ".weg", "credentials.toml")); err != nil {
		t.Fatal(err)
	}
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	s.change()

	t.Chdir(s.dir)
	_, err := Pull(t.Context(), PullOptions{Runner: s.git})
	wantCode(t, err, errs.CodeNoCredentials, errs.ExitUsage)

	writeGlobalCreds(t, filepath.Join(configHome, "weg"), prePhaseCredentials)
	s.git.argv = nil
	s.pull(PullOptions{})
	if got := gitRun(t, s.dir, "log", "-1", "--format=%an", "HEAD^"); got != "Bob" {
		t.Errorf("the pull replayed %q's change, want Bob's", got)
	}
}

// No event a clone reports carries the secret, whether it came from the
// flags or from the credentials file.
func TestCloneEventsCarryNoSecret(t *testing.T) {
	const marker = "s3cr3t-7f2c9e1d-do-not-print"
	for name, saved := range map[string]bool{"flags": false, "saved": true} {
		t.Run(name, func(t *testing.T) {
			s := newSequence(t)
			configDir := t.TempDir()
			opts := CloneOptions{
				NonInteractive: true, Exclude: cloneExcludes, Runner: s.git,
				Creds: creds.New(creds.Options{
					Getenv: func(string) string { return "" }, ConfigDir: configDir, Keyring: &trapKeyring{},
				}),
			}
			if saved {
				writeGlobalCreds(t, configDir, "[site.\"127.0.0.1\"]\napi_key = \"key\"\napi_secret = \""+marker+"\"\n")
			} else {
				opts.APIKey, opts.APISecret = "key", marker
			}
			events := &recorder{}
			opts.Events = events
			if err := Clone(t.Context(), []string{s.srv.URL, s.dir}, opts); err != nil {
				t.Fatalf("clone: %v", err)
			}
			if len(events.events) == 0 {
				t.Fatal("the clone reported no events")
			}
			for _, ev := range events.events {
				if strings.Contains(ev.Text, marker) {
					t.Errorf("event %d carries the secret: %q", ev.Kind, ev.Text)
				}
			}
		})
	}
}

// answers is a Prompter that gives its lines in order.
type answers []string

func (a *answers) Line(string) (string, error) {
	if len(*a) == 0 {
		return "", io.EOF
	}
	line := (*a)[0]
	*a = (*a)[1:]
	return line, nil
}

// The export keeps its own copy of the credentials only when the store
// does not hold them: credentials from the flags, or typed in and not
// saved, go to .weg/credentials.toml; saved ones, or ones just saved at the
// prompt, stay out of it. A save says where it put the secret.
func TestCloneWritesExportCredentialsOnlyOutsideTheStore(t *testing.T) {
	tests := []struct {
		name       string
		flags      bool
		stored     bool
		answers    answers
		wantExport bool
		wantSaved  bool
	}{
		{name: "flags", flags: true, wantExport: true},
		{name: "stored", stored: true},
		{name: "prompt saved", answers: answers{"key", "secret", "y"}, wantSaved: true},
		{name: "prompt declined", answers: answers{"key", "secret", "n"}, wantExport: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSequence(t)
			configDir := t.TempDir()
			ring := &trapKeyring{}
			m := creds.New(creds.Options{
				Getenv: func(string) string { return "" }, GOOS: "linux", ConfigDir: configDir, Keyring: ring,
			})
			events := &recorder{}
			opts := CloneOptions{Exclude: cloneExcludes, Runner: s.git, Events: events, Creds: m}
			switch {
			case tt.flags:
				opts.APIKey, opts.APISecret, opts.NonInteractive = "key", "secret", true
			case tt.stored:
				writeGlobalCreds(t, configDir, prePhaseCredentials)
				opts.NonInteractive = true
			default:
				opts.Prompt = &tt.answers
			}
			if err := Clone(t.Context(), []string{s.srv.URL, s.dir}, opts); err != nil {
				t.Fatalf("clone: %v", err)
			}

			got, err := m.Lookup(t.Context(), creds.Request{Host: "127.0.0.1", ExportDir: s.dir})
			if err != nil {
				t.Fatal(err)
			}
			if inExport := got.Source == creds.SourceExport; inExport != tt.wantExport {
				t.Errorf("credentials come from %s; export credentials written = %v, want %v", got.Source, inExport, tt.wantExport)
			}
			if got.Key != "key" || got.Secret.Reveal() != "secret" {
				t.Errorf("credentials = %q/%q, want key/secret", got.Key, got.Secret.Reveal())
			}
			path := filepath.Join(configDir, "credentials.toml")
			want := creds.Saved{Host: "127.0.0.1", Store: creds.KindFile, Path: path}.String()
			saidSaved := slices.Contains(events.texts(EventStep), want)
			if saidSaved != tt.wantSaved {
				t.Errorf("step %q reported = %v, want %v; steps: %q", want, saidSaved, tt.wantSaved, events.texts(EventStep))
			}
			if loc := m.Where("127.0.0.1", ""); (tt.wantSaved || tt.stored) != (loc.Source == creds.SourceFile) {
				t.Errorf("after the clone the credentials file gives %s, want saved = %v", loc.Source, tt.wantSaved || tt.stored)
			}
			if n := ring.calls.Load(); n != 0 {
				t.Errorf("the keyring was called %d times", n)
			}
		})
	}
}

// A clone with credentials from the flags writes them into the export, and
// nothing that write leaves behind, such as a lock file, reaches the index
// or any commit, with history or without.
func TestCloneCommitsNoLockFile(t *testing.T) {
	for _, noHistory := range []bool{false, true} {
		t.Run(map[bool]string{false: "history", true: "no history"}[noHistory], func(t *testing.T) {
			s := newSequence(t)
			m := creds.New(creds.Options{
				Getenv: func(string) string { return "" }, GOOS: "linux", ConfigDir: t.TempDir(), Keyring: &trapKeyring{},
			})
			s.clone(CloneOptions{NoHistory: noHistory, Creds: m})
			if _, err := os.Stat(filepath.Join(s.dir, ".weg", "credentials.toml")); err != nil {
				t.Fatalf("the clone wrote no export credentials: %v", err)
			}
			paths := gitRun(t, s.dir, "ls-files") + "\n" + gitRun(t, s.dir, "log", "--all", "--name-only", "--format=")
			for _, p := range strings.Fields(paths) {
				if strings.HasSuffix(p, ".lock") || strings.HasSuffix(p, "credentials.toml") {
					t.Errorf("the clone tracks %s", p)
				}
			}
		})
	}
}
