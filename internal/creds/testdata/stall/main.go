// Command stall owns org.freedesktop.secrets on the session bus and never
// answers Unlock or OpenSession, the way a Secret Service stuck behind an
// unanswered unlock dialog behaves. scripts/secret-service-test.sh runs it
// on a private session bus to prove the keyring probe limit.
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/godbus/dbus/v5"
)

type svc struct{}

// OpenSession never returns in practice.
func (svc) OpenSession(string, dbus.Variant) (dbus.Variant, dbus.ObjectPath, *dbus.Error) {
	time.Sleep(time.Hour)
	return dbus.MakeVariant(""), "/", nil
}

// Unlock never returns in practice.
func (svc) Unlock([]dbus.ObjectPath) ([]dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	time.Sleep(time.Hour)
	return nil, "/", nil
}

func main() {
	c, err := dbus.SessionBus()
	if err != nil {
		fmt.Fprintln(os.Stderr, "stall:", err)
		os.Exit(1)
	}
	if err := c.Export(svc{}, "/org/freedesktop/secrets", "org.freedesktop.Secret.Service"); err != nil {
		fmt.Fprintln(os.Stderr, "stall:", err)
		os.Exit(1)
	}
	r, err := c.RequestName("org.freedesktop.secrets", dbus.NameFlagDoNotQueue)
	if err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		fmt.Fprintln(os.Stderr, "stall: could not own org.freedesktop.secrets:", r, err)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "stall: owns org.freedesktop.secrets")
	time.Sleep(time.Hour)
}
