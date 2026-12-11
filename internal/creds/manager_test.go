package creds

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/credtoml"
)

const hostA, hostB = "erp.example.com", "crm.example.com"

// headlessEnv is a session with no D-Bus bus and no display.
var headlessEnv = map[string]string{}

func envOf(env map[string]string) func(string) string {
	return func(k string) string { return env[k] }
}

// newManager returns a Manager over a fresh config directory and the path
// of its credentials file. Keyring items live under a service named after
// the test, so tests sharing go-keyring's mock never see each other's.
func newManager(t *testing.T, env map[string]string, ring Keyring, tune ...func(*Options)) (*Manager, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "weg")
	o := Options{
		Getenv: envOf(env), GOOS: "linux", ConfigDir: dir, Keyring: ring,
		Service: "weg-test-" + t.Name(),
	}
	for _, f := range tune {
		f(&o)
	}
	return New(o), filepath.Join(dir, fileName)
}

func writeCreds(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func record(t *testing.T, path, host string) (credtoml.Entry, bool) {
	t.Helper()
	f, err := credtoml.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := f.Sites[host]
	return e, ok
}

func wantLookup(t *testing.T, m *Manager, r Request, key, secret string, source Source) {
	t.Helper()
	got, err := m.Lookup(context.Background(), r)
	if err != nil || got.Key != key || got.Secret.Reveal() != secret || got.Source != source {
		t.Errorf("Lookup(%s) = %+v, %v; want key %q from %s", r.Host, got, err, key, source)
	}
}

// trapKeyring fails the test on any call.
type trapKeyring struct{ t *testing.T }

func (k trapKeyring) Get(service, user string) (string, error) {
	k.t.Errorf("keyring Get(%q, %q) called", service, user)
	return "", errors.New("trap")
}

func (k trapKeyring) Set(service, user, _ string) error {
	k.t.Errorf("keyring Set(%q, %q) called", service, user)
	return errors.New("trap")
}

func (k trapKeyring) Delete(service, user string) error {
	k.t.Errorf("keyring Delete(%q, %q) called", service, user)
	return errors.New("trap")
}

// brokenKeyring fails every call the way a missing Secret Service does.
type brokenKeyring struct{}

var errBroken = errors.New("org.freedesktop.secrets was not provided by any .service files")

func (brokenKeyring) Get(_, _ string) (string, error) { return "", errBroken }
func (brokenKeyring) Set(_, _, _ string) error        { return errBroken }
func (brokenKeyring) Delete(_, _ string) error        { return errBroken }

func TestLookupPrecedence(t *testing.T) {
	export := t.TempDir()
	half := t.TempDir()
	tests := []struct {
		name   string
		env    map[string]string
		req    Request
		key    string
		secret string
		source Source
	}{
		{
			"flags over env",
			map[string]string{EnvKeyVar: "nk", EnvSecretVar: "ns"},
			Request{Key: "lk", Secret: "ls"},
			"lk", "ls", SourceFlags,
		},
		{
			"env over export",
			map[string]string{EnvKeyVar: "nk", EnvSecretVar: "ns"},
			Request{ExportDir: export},
			"nk", "ns", SourceEnv,
		},
		{
			"key flag with env secret",
			map[string]string{EnvSecretVar: "ns"},
			Request{Key: "lk", ExportDir: export},
			"lk", "ns", SourceFlags,
		},
		{
			"env key with secret flag",
			map[string]string{EnvKeyVar: "nk"},
			Request{Secret: "ls", ExportDir: export},
			"nk", "ls", SourceFlags,
		},
		{
			"half from env falls through",
			map[string]string{EnvKeyVar: "nk"},
			Request{ExportDir: export},
			"ek", "es", SourceExport,
		},
		{"export over file", headlessEnv, Request{ExportDir: export}, "ek", "es", SourceExport},
		{"half export falls through", headlessEnv, Request{ExportDir: half}, "fk", "fs", SourceFile},
		{"file record", headlessEnv, Request{}, "fk", "fs", SourceFile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, path := newManager(t, tt.env, trapKeyring{t})
			writeCreds(t, path, "[site.\""+hostA+"\"]\napi_key = \"fk\"\napi_secret = \"fs\"\n")
			if err := m.SaveExport(export, "ek", "es"); err != nil {
				t.Fatal(err)
			}
			if err := credtoml.WriteExport(half, credtoml.Entry{APIKey: "hk"}); err != nil {
				t.Fatal(err)
			}
			tt.req.Host = hostA
			wantLookup(t, m, tt.req, tt.key, tt.secret, tt.source)
		})
	}
}

func TestLookupWithoutCredentials(t *testing.T) {
	m, path := newManager(t, headlessEnv, trapKeyring{t})
	writeCreds(t, path, "[site.\""+hostB+"\"]\nusername = \"u\"\n")
	for _, host := range []string{hostA, hostB} {
		_, err := m.Lookup(context.Background(), Request{Host: host})
		e := errsCode(t, err, errs.CodeNoCredentials, errs.ExitUsage)
		for _, want := range []string{host, "weg remote login", EnvKeyVar, EnvSecretVar, "--api-key"} {
			if !strings.Contains(e.Message, want) {
				t.Errorf("%s: message %q lacks %q", host, e.Message, want)
			}
		}
	}
}

// TestHeadlessNeverCallsKeyring runs a host recorded in the keyring through
// every call under every headless environment, with a keyring that fails
// the test when touched.
func TestHeadlessNeverCallsKeyring(t *testing.T) {
	envs := map[string]map[string]string{
		"CI=1":                       with(desktop, "CI", "1"),
		"CI=true":                    with(desktop, "CI", "true"),
		"SSH_CONNECTION":             with(desktop, "SSH_CONNECTION", "10.0.0.1 50000 10.0.0.2 22"),
		"no D-Bus":                   with(desktop, "DBUS_SESSION_BUS_ADDRESS", ""),
		"no display":                 with(desktop, "WAYLAND_DISPLAY", ""),
		"WEG_CREDENTIALS_STORE=file": with(desktop, EnvStore, "file"),
	}
	for name, env := range envs {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			m, path := newManager(t, env, trapKeyring{t})
			writeCreds(t, path, "[site.\""+hostA+"\"]\nstore = \"keyring\"\nusername = \"u\"\n")

			_, err := m.Lookup(ctx, Request{Host: hostA})
			wantRefusal(t, err)
			_, err = m.Delete(ctx, hostA)
			wantRefusal(t, err)
			if e, ok := record(t, path, hostA); !ok || e.Store != credtoml.StoreKeyring {
				t.Errorf("record after a refused Delete = %+v, %v; want it kept", e, ok)
			}
			if loc := m.Where(hostA, ""); loc.Source != SourceKeyring || loc.Path != path {
				t.Errorf("Where = %+v, want keyring recorded in %s", loc, path)
			}

			s, err := m.Save(ctx, hostA, "k2", "s2")
			if err != nil || s.Store != KindFile || !s.LeftInKeyring {
				t.Fatalf("Save = %+v, %v; want the file, with the keyring copy left", s, err)
			}
			if e, _ := record(t, path, hostA); e.Username != "u" {
				t.Errorf("Save dropped the username: %+v", e)
			}
			wantLookup(t, m, Request{Host: hostA}, "k2", "s2", SourceFile)
			if r, err := m.Delete(ctx, hostA); err != nil || !r.File || r.Keyring {
				t.Errorf("Delete = %+v, %v; want the file record only", r, err)
			}
		})
	}
}

func wantRefusal(t *testing.T, err error) {
	t.Helper()
	e := errsCode(t, err, errs.CodeKeyringUnavailable, errs.ExitRefused)
	for _, want := range []string{hostA, EnvKeyVar, EnvSecretVar, EnvStore + "=keyring"} {
		if !strings.Contains(e.Message, want) {
			t.Errorf("message %q lacks %q", e.Message, want)
		}
	}
}

func TestRecordedKeyringReadOnDesktop(t *testing.T) {
	ctx := context.Background()
	m, path := newManager(t, desktop, SystemKeyring())
	s, err := m.Save(ctx, hostA, "k", "s")
	if err != nil || s.Store != KindKeyring || s.Fallback != "" {
		t.Fatalf("Save = %+v, %v; want the keyring", s, err)
	}
	if e, _ := record(t, path, hostA); e != (credtoml.Entry{Store: credtoml.StoreKeyring}) {
		t.Errorf("record = %+v, want only the store", e)
	}
	again := New(Options{
		Getenv: envOf(desktop), GOOS: "linux", ConfigDir: filepath.Dir(path),
		Keyring: SystemKeyring(), Service: "weg-test-" + t.Name(),
	})
	wantLookup(t, again, Request{Host: hostA}, "k", "s", SourceKeyring)
	if loc := again.Where(hostA, ""); loc.Source != SourceKeyring {
		t.Errorf("Where = %+v, want keyring", loc)
	}
}

func TestForcedKeyringFailureIsAnError(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		head string
	}{
		"environment": {with(headlessEnv, EnvStore, "keyring"), ""},
		"config":      {headlessEnv, "store = \"keyring\"\n\n"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			m, path := newManager(t, tc.env, brokenKeyring{})
			writeCreds(t, path, tc.head+"[site.\""+hostA+"\"]\nstore = \"keyring\"\n")

			_, err := m.Save(ctx, hostB, "k", "s")
			e := errsCode(t, err, errs.CodeKeyringFailed, errs.ExitFailure)
			if !errors.Is(err, errBroken) || !strings.Contains(e.Message, "was chosen") {
				t.Errorf("Save error = %v, want the keyring's cause", err)
			}
			if _, ok := record(t, path, hostB); ok {
				t.Error("a failed forced keyring save fell back to the file")
			}
			_, err = m.Lookup(ctx, Request{Host: hostA})
			wantCode(t, err, errs.CodeKeyringFailed, errs.ExitFailure)
			_, err = m.Delete(ctx, hostA)
			wantCode(t, err, errs.CodeKeyringFailed, errs.ExitFailure)
			if _, ok := record(t, path, hostA); !ok {
				t.Error("a failed Delete removed the file record")
			}
		})
	}
}

func TestForcedKeyringTimeout(t *testing.T) {
	ring := newFake(t, hostA)
	m, _ := newManager(t, with(headlessEnv, EnvStore, "keyring"), ring, func(o *Options) {
		o.CallTimeout = 50 * time.Millisecond
	})
	_, err := m.Save(context.Background(), hostA, "k", "s")
	e := errsCode(t, err, errs.CodeKeyringTimeout, errs.ExitFailure)
	if !e.Retryable {
		t.Error("a timeout is not retryable")
	}
}

func TestProbeFailureFallsBackOnSaveWithOneNotice(t *testing.T) {
	ctx := context.Background()
	ring := newFake(t, probeAccount)
	var notices []string
	m, path := newManager(t, desktop, ring, func(o *Options) {
		o.ProbeTimeout = 50 * time.Millisecond
		o.Notice = func(s string) { notices = append(notices, s) }
	})
	writeCreds(t, path, "[site.\"kept.example.com\"]\nstore = \"keyring\"\n")
	reason := "keyring is locked or did not answer in 50ms"
	for _, host := range []string{hostA, hostB} {
		s, err := m.Save(ctx, host, "k-"+host, "s")
		if err != nil || s.Store != KindFile || s.Fallback != reason {
			t.Fatalf("Save %s = %+v, %v; want the file, falling back", host, s, err)
		}
		if !strings.HasSuffix(s.String(), "; no usable keyring: "+reason) {
			t.Errorf("Saved = %q", s)
		}
		wantLookup(t, m, Request{Host: host}, "k-"+host, "s", SourceFile)
	}
	if want := []string{reason + "; using the file for now"}; fmt.Sprint(notices) != fmt.Sprint(want) {
		t.Errorf("notices = %q, want %q", notices, want)
	}
	_, err := m.Lookup(ctx, Request{Host: "kept.example.com"})
	e := errsCode(t, err, errs.CodeKeyringUnavailable, errs.ExitRefused)
	if !strings.Contains(e.Message, reason) {
		t.Errorf("message %q lacks the probe reason", e.Message)
	}
	if n := ring.calls.Load(); n != 1 {
		t.Errorf("keyring calls = %d, want the one probe", n)
	}
	if got := DefaultProbeTimeout.String(); got != "3s" {
		t.Errorf("default probe wording says %q, want 3s", got)
	}
}

// prePhaseEntry is a host as the credentials file held it before stores
// were recorded.
const prePhaseEntry = "[site]\n" +
	"  [site.\"" + hostA + "\"]\n" +
	"    api_key = \"k1\"\n" +
	"    api_secret = \"s1\"\n" +
	"    username = \"u\"\n" +
	"    password = \"p\"\n" +
	"  [site.\"" + hostB + "\"]\n" +
	"    api_key = \"kb\"\n" +
	"    api_secret = \"sb\"\n"

func TestLoginMigratesOldEntry(t *testing.T) {
	tests := []struct {
		name  string
		env   map[string]string
		store Kind
		want  credtoml.Entry
		from  Source
	}{
		{
			"desktop moves it to the keyring", desktop, KindKeyring,
			credtoml.Entry{Username: "u", Password: "p", Store: credtoml.StoreKeyring},
			SourceKeyring,
		},
		{
			"headless rewrites it in the file", headlessEnv, KindFile,
			credtoml.Entry{APIKey: "k2", APISecret: "s2", Username: "u", Password: "p", Store: credtoml.StoreFile},
			SourceFile,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, path := newManager(t, tt.env, SystemKeyring())
			writeCreds(t, path, prePhaseEntry)
			wantLookup(t, m, Request{Host: hostA}, "k1", "s1", SourceFile)
			s, err := m.Save(context.Background(), hostA, "k2", "s2")
			if err != nil || s.Store != tt.store || s.LeftInKeyring {
				t.Fatalf("Save = %+v, %v; want %s", s, err, tt.store)
			}
			if e, _ := record(t, path, hostA); e != tt.want {
				t.Errorf("record = %+v, want %+v", e, tt.want)
			}
			if e, _ := record(t, path, hostB); e != (credtoml.Entry{APIKey: "kb", APISecret: "sb"}) {
				t.Errorf("other host = %+v, want it untouched", e)
			}
			wantLookup(t, m, Request{Host: hostA}, "k2", "s2", tt.from)
		})
	}
}

func TestConcurrentSavesKeepBothHosts(t *testing.T) {
	const rounds = 50
	dir := filepath.Join(t.TempDir(), "weg")
	managers := map[string]*Manager{}
	for _, host := range []string{hostA, hostB} {
		managers[host] = New(Options{Getenv: envOf(headlessEnv), GOOS: "linux", ConfigDir: dir, Keyring: trapKeyring{t}})
	}
	var wg sync.WaitGroup
	errc := make(chan error, 2*rounds)
	for host, m := range managers {
		wg.Go(func() {
			for i := range rounds {
				_, err := m.Save(context.Background(), host, fmt.Sprintf("%s-%d", host, i), "s")
				errc <- err
			}
		})
	}
	wg.Wait()
	close(errc)
	for err := range errc {
		if err != nil {
			t.Fatal(err)
		}
	}
	for host, m := range managers {
		wantLookup(t, m, Request{Host: host}, fmt.Sprintf("%s-%d", host, rounds-1), "s", SourceFile)
	}
}

func TestLogoutDeletesFromBothStores(t *testing.T) {
	ctx := context.Background()
	m, path := newManager(t, desktop, SystemKeyring())
	writeCreds(t, path, "[site.\""+hostB+"\"]\napi_key = \"kb\"\napi_secret = \"sb\"\n")
	if _, err := m.Save(ctx, hostA, "k", "s"); err != nil {
		t.Fatal(err)
	}
	r, err := m.Delete(ctx, hostA)
	if err != nil || r != (Removed{Host: hostA, Keyring: true, File: true, Path: path}) {
		t.Fatalf("Delete = %+v, %v; want both stores", r, err)
	}
	if want := "Credentials for " + hostA + " removed from the system keyring and " + path; r.String() != want {
		t.Errorf("Removed = %q, want %q", r, want)
	}
	if _, gerr := SystemKeyring().Get("weg-test-"+t.Name(), hostA); !errors.Is(gerr, ErrNotFound) {
		t.Errorf("keyring item after Delete: %v", gerr)
	}
	if _, ok := record(t, path, hostA); ok {
		t.Error("file record survived Delete")
	}
	r, err = m.Delete(ctx, hostB)
	if err != nil || r.Keyring || !r.File {
		t.Errorf("Delete of a file host = %+v, %v; want the file record only", r, err)
	}
	r, err = m.Delete(ctx, hostB)
	if err != nil || r.String() != "No credentials for "+hostB+" were stored" {
		t.Errorf("second Delete = %q, %v", r, err)
	}
}

func TestDefaultConfigDir(t *testing.T) {
	ring := newFake(t)
	restore := UseKeyring(ring)
	defer restore()
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	m := Default(nil)
	if m.dir != filepath.Join(xdg, "weg") || m.ring.ring != ring || m.ring.opts != (KeyringOptions{
		Service: DefaultService, ProbeTimeout: DefaultProbeTimeout, CallTimeout: DefaultCallTimeout,
	}) {
		t.Errorf("Default = dir %q, ring %v, opts %+v", m.dir, m.ring.ring, m.ring.opts)
	}
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", home)
	if m := Default(nil); m.dir != filepath.Join(home, ".config", "weg") {
		t.Errorf("Default dir = %q, want under HOME", m.dir)
	}
	restore()
	if _, ok := currentKeyring().(systemKeyring); !ok {
		t.Errorf("restore left %T in place", currentKeyring())
	}
}

// ForEnv reads everything from the environment it is handed: the
// credentials file under that HOME, or that XDG_CONFIG_HOME, and the CI
// variable that picks the file store. The process environment is not
// read, so the test leaves it alone and runs in parallel.
func TestForEnvReadsTheGivenEnvironment(t *testing.T) {
	t.Parallel()
	home, xdg := t.TempDir(), t.TempDir()
	writeCreds(t, filepath.Join(home, ".config", "weg", fileName),
		"[site.\""+hostA+"\"]\napi_key = \"hk\"\napi_secret = \"hs\"\n")
	writeCreds(t, filepath.Join(xdg, "weg", fileName),
		"[site.\""+hostA+"\"]\napi_key = \"xk\"\napi_secret = \"xs\"\n")

	m := ForEnv(envOf(map[string]string{"HOME": home, "CI": "1"}), nil)
	wantLookup(t, m, Request{Host: hostA}, "hk", "hs", SourceFile)
	if loc := m.Where(hostA, ""); loc.Path != filepath.Join(home, ".config", "weg", fileName) {
		t.Errorf("Where = %+v, want the file under the given HOME", loc)
	}

	m = ForEnv(envOf(map[string]string{"HOME": home, "XDG_CONFIG_HOME": xdg, "CI": "1"}), nil)
	wantLookup(t, m, Request{Host: hostA}, "xk", "xs", SourceFile)

	m = ForEnv(envOf(map[string]string{"HOME": home, "CI": "1", EnvKeyVar: "ek", EnvSecretVar: "es"}), nil)
	wantLookup(t, m, Request{Host: hostA}, "ek", "es", SourceEnv)
}

func TestNoConfigDir(t *testing.T) {
	m := New(Options{Getenv: envOf(headlessEnv), Keyring: trapKeyring{t}})
	_, err := m.Lookup(context.Background(), Request{Host: hostA})
	wantCode(t, err, errs.CodeConfig, errs.ExitFailure)
	if _, err := m.Lookup(context.Background(), Request{Host: hostA, Key: "k", Secret: "s"}); err != nil {
		t.Errorf("flags need no file: %v", err)
	}
}
