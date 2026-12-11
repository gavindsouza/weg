package creds

import (
	"fmt"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
)

// EnvStore is the environment variable that forces a store.
const EnvStore = "WEG_CREDENTIALS_STORE"

// Decision is the store Detect picked and why.
type Decision struct {
	// Store is the store to use. Keyring is still to be probed unless
	// Forced, and a forced keyring that fails is an error, not a fallback.
	Store Kind
	// Forced is true when the environment or the credentials file named
	// the store.
	Forced bool
	// Reason says why, for a status line.
	Reason string
}

// Detect picks the credentials store without touching either store.
// getenv reads the environment, goos is the target system and configured is
// the credentials file's top-level store, empty when unset.
//
// The order is: WEG_CREDENTIALS_STORE, then configured, then a CI run, an
// SSH session, no D-Bus session bus and no display, each of which means the
// file. Systems other than linux and darwin always use the file. Only a
// desktop session gets the keyring, unforced, so the caller probes it.
func Detect(getenv func(string) string, goos, configured string) (Decision, error) {
	if d, ok, err := forced(getenv(EnvStore), configured); ok || err != nil {
		return d, err
	}
	if d, ok := headless(getenv, goos); ok {
		return d, nil
	}
	return Decision{Store: KindKeyring, Reason: "desktop session"}, nil
}

// forced applies the environment variable, then the configured store.
func forced(env, configured string) (Decision, bool, error) {
	v, where, reason := env, EnvStore, EnvStore+"="+env
	if v == "" {
		v, where, reason = configured, `the credentials file key "store"`,
			fmt.Sprintf("store = %q in the credentials file", configured)
	}
	if v == "" {
		return Decision{}, false, nil
	}
	k, err := parseKind(v, where)
	if err != nil {
		return Decision{}, false, err
	}
	return Decision{Store: k, Forced: true, Reason: reason}, true, nil
}

func parseKind(v, where string) (Kind, error) {
	switch Kind(v) {
	case KindFile, KindKeyring:
		return Kind(v), nil
	}
	return "", errs.Usage(errs.CodeUsage, fmt.Sprintf("%s must be %q or %q, not %q", where, KindFile, KindKeyring, v))
}

// headless reports the file store when the session could not show a
// keyring prompt to anyone, or the system has no supported keyring.
func headless(getenv func(string) string, goos string) (Decision, bool) {
	file := func(reason string) (Decision, bool) { return Decision{Store: KindFile, Reason: reason}, true }
	if truthy(getenv("CI")) {
		return file("CI is set")
	}
	if goos != "linux" && goos != "darwin" {
		return file("weg has no keyring support on " + goos)
	}
	if getenv("SSH_CONNECTION") != "" || getenv("SSH_TTY") != "" {
		return file("SSH session")
	}
	if goos == "linux" {
		if getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
			return file("no D-Bus session bus")
		}
		if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
			return file("no display")
		}
	}
	return Decision{}, false
}

// truthy reads CI the way CI systems set it: anything but empty, 0, false
// or no.
func truthy(v string) bool {
	switch strings.ToLower(v) {
	case "", "0", "false", "no":
		return false
	}
	return true
}
