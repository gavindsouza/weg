package target

import (
	"os"
	"testing"

	"github.com/gavindsouza/weg/internal/creds"
)

// TestMain runs every test of this package away from the machine's
// credentials: HOME and the XDG directories point at scratch directories,
// the variables that pick a store or carry a credential are cleared, and the
// keyring a default Manager would use panics when called.
func TestMain(m *testing.M) {
	var dirs []string
	defer func() {
		for _, d := range dirs {
			_ = os.RemoveAll(d)
		}
	}()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME"} {
		d, err := os.MkdirTemp("", "weg-frappe-target-test-")
		if err != nil {
			panic(err)
		}
		dirs = append(dirs, d)
		if err := os.Setenv(k, d); err != nil {
			panic(err)
		}
	}
	for _, k := range []string{
		"DBUS_SESSION_BUS_ADDRESS", "DISPLAY", "WAYLAND_DISPLAY",
		creds.EnvKeyVar, creds.EnvSecretVar, creds.EnvStore,
	} {
		if err := os.Unsetenv(k); err != nil {
			panic(err)
		}
	}
	defer creds.UseKeyring(panicKeyring{})()
	m.Run()
}

// panicKeyring stands in for the system keyring; no test may reach it.
type panicKeyring struct{}

func (panicKeyring) Get(string, string) (string, error) { panic("the system keyring was called") }
func (panicKeyring) Set(string, string, string) error   { panic("the system keyring was called") }
func (panicKeyring) Delete(string, string) error        { panic("the system keyring was called") }
