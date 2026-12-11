package creds

import (
	"errors"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

// desktop is a Linux desktop session: a session bus and a display.
var desktop = map[string]string{
	"DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus",
	"WAYLAND_DISPLAY":          "wayland-0",
}

func with(base map[string]string, kv ...string) map[string]string {
	env := map[string]string{}
	for k, v := range base {
		env[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		env[kv[i]] = kv[i+1]
	}
	return env
}

func TestDetect(t *testing.T) {
	tests := []struct {
		name       string
		goos       string
		env        map[string]string
		configured string
		store      Kind
		forced     bool
		reason     string
	}{
		{"linux desktop", "linux", desktop, "", KindKeyring, false, "desktop session"},
		{"linux x11", "linux", with(desktop, "WAYLAND_DISPLAY", "", "DISPLAY", ":0"), "", KindKeyring, false, "desktop"},
		{"linux no bus", "linux", with(desktop, "DBUS_SESSION_BUS_ADDRESS", ""), "", KindFile, false, "no D-Bus session bus"},
		{"linux no display", "linux", with(nil, "DBUS_SESSION_BUS_ADDRESS", "x"), "", KindFile, false, "no display"},
		{"linux empty env", "linux", nil, "", KindFile, false, "no D-Bus session bus"},
		{"linux ssh connection", "linux", with(desktop, "SSH_CONNECTION", "1 2 3 4"), "", KindFile, false, "SSH session"},
		{"linux ssh tty", "linux", with(desktop, "SSH_TTY", "/dev/pts/1"), "", KindFile, false, "SSH session"},
		{"CI=true", "linux", with(desktop, "CI", "true"), "", KindFile, false, "CI is set"},
		{"CI=1", "linux", with(desktop, "CI", "1"), "", KindFile, false, "CI is set"},
		{"CI=yes", "linux", with(desktop, "CI", "yes"), "", KindFile, false, "CI is set"},
		{"CI=TRUE", "linux", with(desktop, "CI", "TRUE"), "", KindFile, false, "CI is set"},
		{"CI=woodpecker", "linux", with(desktop, "CI", "woodpecker"), "", KindFile, false, "CI is set"},
		{"CI empty", "linux", with(desktop, "CI", ""), "", KindKeyring, false, "desktop"},
		{"CI=0", "linux", with(desktop, "CI", "0"), "", KindKeyring, false, "desktop"},
		{"CI=false", "linux", with(desktop, "CI", "false"), "", KindKeyring, false, "desktop"},
		{"CI=False", "linux", with(desktop, "CI", "False"), "", KindKeyring, false, "desktop"},
		{"CI=no", "linux", with(desktop, "CI", "no"), "", KindKeyring, false, "desktop"},
		{"CI=NO", "linux", with(desktop, "CI", "NO"), "", KindKeyring, false, "desktop"},
		{"env forces file", "linux", with(desktop, EnvStore, "file"), "", KindFile, true, EnvStore + "=file"},
		{"env forces keyring", "linux", with(nil, EnvStore, "keyring"), "", KindKeyring, true, EnvStore + "=keyring"},
		{
			"env forces keyring in CI over ssh", "linux", with(nil, EnvStore, "keyring", "CI", "true", "SSH_TTY", "x"), "",
			KindKeyring, true, EnvStore,
		},
		{"config forces file", "linux", desktop, "file", KindFile, true, `store = "file" in the credentials file`},
		{"config forces keyring headless", "linux", nil, "keyring", KindKeyring, true, `store = "keyring"`},
		{"env beats config", "linux", with(nil, EnvStore, "file"), "keyring", KindFile, true, EnvStore + "=file"},
		{"env beats config keyring", "linux", with(nil, EnvStore, "keyring"), "file", KindKeyring, true, EnvStore},
		{"darwin desktop", "darwin", nil, "", KindKeyring, false, "desktop session"},
		{"darwin needs no bus or display", "darwin", with(nil, "DISPLAY", ""), "", KindKeyring, false, "desktop"},
		{"darwin ssh connection", "darwin", with(nil, "SSH_CONNECTION", "1 2 3 4"), "", KindFile, false, "SSH session"},
		{"darwin ssh tty", "darwin", with(nil, "SSH_TTY", "/dev/ttys001"), "", KindFile, false, "SSH session"},
		{"darwin CI", "darwin", with(nil, "CI", "true"), "", KindFile, false, "CI is set"},
		{
			"darwin forced keyring over ssh", "darwin", with(nil, "SSH_TTY", "x", EnvStore, "keyring"), "",
			KindKeyring, true, EnvStore,
		},
		{"windows", "windows", desktop, "", KindFile, false, "no keyring support on windows"},
		{"freebsd", "freebsd", desktop, "", KindFile, false, "no keyring support on freebsd"},
		{"windows CI", "windows", with(nil, "CI", "true"), "", KindFile, false, "CI is set"},
		{"windows forced keyring", "windows", with(nil, EnvStore, "keyring"), "", KindKeyring, true, EnvStore},
		{"windows config file", "windows", nil, "file", KindFile, true, "credentials file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Detect(func(k string) string { return tt.env[k] }, tt.goos, tt.configured)
			if err != nil {
				t.Fatalf("Detect: %v", err)
			}
			if got.Store != tt.store || got.Forced != tt.forced {
				t.Errorf("Detect = %+v, want store %s forced %v", got, tt.store, tt.forced)
			}
			if !strings.Contains(got.Reason, tt.reason) {
				t.Errorf("Reason = %q, want it to contain %q", got.Reason, tt.reason)
			}
		})
	}
}

func TestDetectInvalid(t *testing.T) {
	tests := []struct {
		name       string
		env        string
		configured string
		want       string
	}{
		{"env", "KEYRING", "", EnvStore + ` must be "file" or "keyring", not "KEYRING"`},
		{"env beats valid config", "vault", "file", EnvStore + ` must be "file" or "keyring", not "vault"`},
		{"config", "", "pass", `the credentials file key "store" must be "file" or "keyring", not "pass"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{EnvStore: tt.env, "CI": "true"}
			got, err := Detect(func(k string) string { return env[k] }, "linux", tt.configured)
			var e *errs.Error
			if !errors.As(err, &e) || e.Code != errs.CodeUsage || e.Exit != errs.ExitUsage {
				t.Fatalf("err = %v, want an errs usage error", err)
			}
			if e.Message != tt.want {
				t.Errorf("message = %q, want %q", e.Message, tt.want)
			}
			if got != (Decision{}) {
				t.Errorf("decision = %+v, want zero", got)
			}
		})
	}
}
