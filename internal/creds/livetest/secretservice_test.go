// Package livetest runs the credentials stores against a real Secret
// Service. It is a test binary of its own because the creds package's tests
// replace the keyring with go-keyring's mock, which would hide a real
// service.
//
// Every test here skips unless scripts/secret-service-test.sh runs it: the
// script starts a private D-Bus session with a throwaway gnome-keyring, or a
// Secret Service that never answers, and names that session in
// WEG_TEST_SECRET_SERVICE. A desktop session bus never qualifies, so these
// tests cannot reach the owner's keyring.
package livetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/creds"
	"github.com/gavindsouza/weg/internal/errs"
)

const host = "live.example.test"

// privateBus skips unless the session bus is the private one the script
// started and named.
func privateBus(t *testing.T) string {
	t.Helper()
	bus := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if want := os.Getenv("WEG_TEST_SECRET_SERVICE"); want == "" || want != bus {
		t.Skip("no private Secret Service: run scripts/secret-service-test.sh")
	}
	return bus
}

// uniqueService is a keyring service name no other test or program uses.
func uniqueService(t *testing.T) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "weg-test-" + strconv.Itoa(os.Getpid()) + "-" + hex.EncodeToString(b)
}

func code(err error) string {
	var e *errs.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestRealSecretService(t *testing.T) {
	bus := privateBus(t)
	service := uniqueService(t)
	ring := creds.SystemKeyring()
	t.Cleanup(func() {
		if err := ring.Delete(service, host); err != nil && !errors.Is(err, creds.ErrNotFound) {
			t.Errorf("cleanup of %s/%s: %v", service, host, err)
		}
	})
	desktop := map[string]string{"DISPLAY": ":0", "DBUS_SESSION_BUS_ADDRESS": bus}
	m := creds.New(creds.Options{
		Getenv:    func(k string) string { return desktop[k] },
		ConfigDir: t.TempDir(),
		Keyring:   ring,
		Service:   service,
	})
	ctx := context.Background()

	saved, err := m.Save(ctx, host, "live-key", creds.Secret("live-secret"))
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.Store != creds.KindKeyring || saved.Fallback != "" {
		t.Fatalf("Save went to %q (fallback %q), want the keyring", saved.Store, saved.Fallback)
	}

	got, err := m.Lookup(ctx, creds.Request{Host: host})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if got.Source != creds.SourceKeyring || got.Key != "live-key" || got.Secret.Reveal() != "live-secret" {
		t.Fatalf("Lookup = key %q from %q, want live-key from the keyring with the saved secret", got.Key, got.Source)
	}

	removed, err := m.Delete(ctx, host)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if !removed.Keyring || !removed.File {
		t.Fatalf("Delete removed keyring=%v file=%v, want both", removed.Keyring, removed.File)
	}

	_, err = m.Lookup(ctx, creds.Request{Host: host})
	if code(err) != errs.CodeNoCredentials {
		t.Fatalf("Lookup after Delete: %v, want %s", err, errs.CodeNoCredentials)
	}
}

// TestStalledSecretServiceProbeLimit runs the probe against a Secret Service
// that owns the bus name and never answers, and shows the real probe limit
// ends the wait.
func TestStalledSecretServiceProbeLimit(t *testing.T) {
	privateBus(t)
	if os.Getenv("WEG_TEST_STALLED_SECRET_SERVICE") != "1" {
		t.Skip("set WEG_TEST_STALLED_SECRET_SERVICE=1 with the stall stub on the private bus")
	}
	s := creds.NewKeyringStore(creds.SystemKeyring(), creds.KeyringOptions{
		Service:      uniqueService(t),
		ProbeTimeout: creds.DefaultProbeTimeout,
	})
	start := time.Now()
	err := s.Probe(context.Background())
	took := time.Since(start)
	t.Logf("probe returned after %s: %v", took.Round(time.Millisecond), err)
	if code(err) != errs.CodeKeyringUnavailable {
		t.Fatalf("Probe: %v, want %s", err, errs.CodeKeyringUnavailable)
	}
	if took < 2900*time.Millisecond || took > 4*time.Second {
		t.Fatalf("Probe took %s, want between 2.9s and 4s", took)
	}
}
