package creds

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zalando/go-keyring"
)

// TestMain swaps go-keyring's provider for its in-memory mock before any
// test runs, so this binary can never reach a real keyring. It also points
// HOME and the XDG directories at a scratch directory and clears every
// variable detection or the stores read.
func TestMain(m *testing.M) {
	keyring.MockInit()
	dir, err := os.MkdirTemp("", "weg-creds-test-")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	for k, v := range map[string]string{
		"HOME":            filepath.Join(dir, "home"),
		"XDG_CONFIG_HOME": filepath.Join(dir, "config"),
		"XDG_DATA_HOME":   filepath.Join(dir, "data"),
	} {
		if err := os.Setenv(k, v); err != nil {
			panic(err)
		}
	}
	for _, k := range []string{
		"DBUS_SESSION_BUS_ADDRESS", "DISPLAY", "WAYLAND_DISPLAY",
		"WEG_API_KEY", "WEG_API_SECRET", EnvStore,
	} {
		if err := os.Unsetenv(k); err != nil {
			panic(err)
		}
	}
	m.Run()
}
