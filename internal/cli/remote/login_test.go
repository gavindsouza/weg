package remote

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

// pingSite answers frappe.ping with status and counts the pings that
// carried the token for key and secret.
func pingSite(t *testing.T, status int, key, secret string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var authed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/method/frappe.ping" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") == "token "+key+":"+secret {
			authed.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"message": "pong"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &authed
}

// A login with the key from its flag and the secret from the environment
// pings the site with both, saves them to the credentials file under the
// given HOME, readable only by its owner, and says so on stdout; progress
// and the clone hint go to stderr. A logout then removes the record.
func TestLoginThenLogout(t *testing.T) {
	t.Parallel()
	srv, authed := pingSite(t, http.StatusOK, "k1", "s1")
	home := t.TempDir()
	env := envOf(map[string]string{"HOME": home, "CI": "1", "WEG_API_SECRET": "s1"})
	path := filepath.Join(home, ".config", "weg", "credentials.toml")

	f, out, errOut := testFactory(env)
	if err := execute(t, NewCmdLogin(f, nil), srv.URL, "--api-key=k1"); err != nil {
		t.Fatalf("login: %v", err)
	}
	if authed.Load() != 1 {
		t.Errorf("%d authenticated pings, want 1", authed.Load())
	}
	if got := out.String(); !strings.Contains(got, "saved in "+path) || strings.Count(got, "\n") != 1 {
		t.Errorf("stdout = %q, want one line saying the credentials are saved in %s", got, path)
	}
	for _, want := range []string{"Connected", "weg remote clone " + srv.URL} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr = %q, want %q", errOut.String(), want)
		}
	}
	wantPrivateFile(t, path, "k1", "s1")

	host := strings.Split(strings.TrimPrefix(srv.URL, "http://"), ":")[0]
	wantLogout(t, env, srv.URL, "Credentials for "+host+" removed from "+path+"\n")
	if data, err := os.ReadFile(path); err != nil || strings.Contains(string(data), "k1") {
		t.Errorf("credentials file after logout %q, %v; want no record", data, err)
	}
	wantLogout(t, env, host, "No saved credentials found for "+host+"\n")
}

// wantPrivateFile checks that path is readable only by its owner and holds
// each of want.
func wantPrivateFile(t *testing.T, path string, want ...string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("%s mode %o, want 0600", path, perm)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range want {
		if !strings.Contains(string(data), w) {
			t.Errorf("%s = %q, want %q in it", path, data, w)
		}
	}
}

// wantLogout runs a logout of arg under env and checks its stdout.
func wantLogout(t *testing.T, env func(string) string, arg, stdout string) {
	t.Helper()
	f, out, _ := testFactory(env)
	if err := execute(t, NewCmdLogout(f, nil), arg); err != nil {
		t.Fatalf("logout %s: %v", arg, err)
	}
	if got := out.String(); got != stdout {
		t.Errorf("logout %s stdout = %q, want %q", arg, got, stdout)
	}
}

// Off a terminal, a login missing a half refuses with exit 3 before it
// reaches the site, naming the flag and the variable that give it.
func TestLoginRefusesWithoutATerminal(t *testing.T) {
	t.Parallel()
	srv, authed := pingSite(t, http.StatusOK, "k", "s")
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"no key", nil, "pass --api-key or set WEG_API_KEY"},
		{"no secret", []string{"--api-key=k"}, "pass --api-secret or set WEG_API_SECRET"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, out, _ := testFactory(envOf(map[string]string{"HOME": t.TempDir(), "CI": "1"}))
			err := execute(t, NewCmdLogin(f, nil), append([]string{srv.URL}, tt.args...)...)
			var e *errs.Error
			if !errors.As(err, &e) || e.Code != errs.CodeNeedsConfirmation || errs.ExitCode(err) != errs.ExitRefused ||
				!strings.Contains(e.Message, tt.want) {
				t.Fatalf("login: %v; want needs_confirmation, exit 3, naming %q", err, tt.want)
			}
			if out.Len() != 0 {
				t.Errorf("stdout = %q, want nothing", out.String())
			}
		})
	}
	if authed.Load() != 0 {
		t.Errorf("%d pings, want none", authed.Load())
	}
}

// A site that refuses the key fails the login with site_auth and saves
// nothing.
func TestLoginRefusedKeySavesNothing(t *testing.T) {
	t.Parallel()
	srv, _ := pingSite(t, http.StatusUnauthorized, "k", "s")
	home := t.TempDir()
	f, out, _ := testFactory(envOf(map[string]string{"HOME": home, "CI": "1"}))
	err := execute(t, NewCmdLogin(f, nil), srv.URL, "--api-key=k", "--api-secret=s")
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeSiteAuth || errs.ExitCode(err) != errs.ExitFailure {
		t.Fatalf("login: %v; want site_auth, exit 1", err)
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", out.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "weg", "credentials.toml")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("credentials file after a refused key: %v; want none", err)
	}
}

func TestLoginURL(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ in, url, host string }{
		{"https://erp.example.com", "https://erp.example.com", "erp.example.com"},
		{"http://erp.example.com", "http://erp.example.com", "erp.example.com"},
		{"erp.example.com", "https://erp.example.com", "erp.example.com"},
		{"localhost:8000", "http://localhost:8000", "localhost"},
		{"127.0.0.1:8000", "http://127.0.0.1:8000", "127.0.0.1"},
		{"bench.local", "http://bench.local", "bench.local"},
	} {
		gotURL, gotHost, err := loginURL(tt.in)
		if err != nil || gotURL != tt.url || gotHost != tt.host {
			t.Errorf("loginURL(%q) = %q, %q, %v; want %q, %q", tt.in, gotURL, gotHost, err, tt.url, tt.host)
		}
	}
	if _, _, err := loginURL("https://"); errs.ExitCode(err) != errs.ExitUsage {
		t.Errorf("loginURL without a host: %v; want a usage error", err)
	}
}

func TestLogoutHost(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"https://erp.example.com/app": "erp.example.com",
		"erp.example.com":             "erp.example.com",
		"http://localhost:8000":       "localhost",
	} {
		if got := logoutHost(in); got != want {
			t.Errorf("logoutHost(%q) = %q, want %q", in, got, want)
		}
	}
}
