package creds

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/gavindsouza/weg/internal/errs"
)

// fakeKeyring answers from a map. A blocked account never answers until the
// test ends.
type fakeKeyring struct {
	mu      sync.Mutex
	items   map[string]string
	blocked map[string]bool
	release chan struct{}
	calls   atomic.Int32
}

func newFake(t *testing.T, blocked ...string) *fakeKeyring {
	t.Helper()
	f := &fakeKeyring{items: map[string]string{}, blocked: map[string]bool{}, release: make(chan struct{})}
	for _, a := range blocked {
		f.blocked[a] = true
	}
	t.Cleanup(func() { close(f.release) })
	return f
}

func (f *fakeKeyring) wait(user string) {
	f.calls.Add(1)
	if f.blocked[user] {
		<-f.release
	}
}

func (f *fakeKeyring) Get(_, user string) (string, error) {
	f.wait(user)
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.items[user]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

func (f *fakeKeyring) Set(_, user, secret string) error {
	f.wait(user)
	f.put(user, secret)
	return nil
}

func (f *fakeKeyring) Delete(_, user string) error {
	f.wait(user)
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.items, user)
	return nil
}

func (f *fakeKeyring) put(user, secret string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items[user] = secret
}

func (f *fakeKeyring) has(user string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.items[user]
	return ok
}

func TestProbeLimit(t *testing.T) {
	if DefaultProbeTimeout != 3*time.Second {
		t.Errorf("DefaultProbeTimeout = %s, want 3s", DefaultProbeTimeout)
	}
	ring := newFake(t, probeAccount)
	s := NewKeyringStore(ring, KeyringOptions{ProbeTimeout: 50 * time.Millisecond})
	start := time.Now()
	err := s.Probe(context.Background())
	if took := time.Since(start); took > time.Second {
		t.Fatalf("probe took %s, want under 1s", took)
	}
	e := errsCode(t, err, errs.CodeKeyringUnavailable, errs.ExitRefused)
	if e.Message != "keyring is locked or did not answer in 50ms" {
		t.Errorf("message = %q", e.Message)
	}
	if !strings.Contains(e.Hint, EnvStore+"=file") {
		t.Errorf("hint = %q, want the override", e.Hint)
	}
	// The result is cached: a second probe and a store call do not reach the
	// keyring again, and the call fails the same way.
	if err := s.Probe(context.Background()); !errors.Is(err, e) {
		t.Errorf("second probe = %v, want the cached %v", err, e)
	}
	if _, err := s.Get(context.Background(), "erp.example.com"); !errors.Is(err, e) {
		t.Errorf("Get after a failed probe = %v, want %v", err, e)
	}
	if n := ring.calls.Load(); n != 1 {
		t.Errorf("keyring calls = %d, want the one probe", n)
	}
}

func TestProbeUsable(t *testing.T) {
	ring := newFake(t)
	s := NewKeyringStore(ring, KeyringOptions{})
	if err := s.Probe(context.Background()); err != nil {
		t.Fatalf("probe of a missing item = %v, want usable", err)
	}
	ring.put(probeAccount, "anything")
	s = NewKeyringStore(ring, KeyringOptions{})
	if err := s.Probe(context.Background()); err != nil {
		t.Fatalf("probe of an existing item = %v, want usable", err)
	}
}

func TestCallLimit(t *testing.T) {
	if DefaultCallTimeout != 15*time.Second {
		t.Errorf("DefaultCallTimeout = %s, want 15s", DefaultCallTimeout)
	}
	if got := NewKeyringStore(nil, KeyringOptions{}).opts.CallTimeout.String(); got != "15s" {
		t.Errorf("default call limit prints as %q, want 15s", got)
	}
	host := "erp.example.com"
	ring := newFake(t, host)
	s := NewKeyringStore(ring, KeyringOptions{CallTimeout: 50 * time.Millisecond})
	ops := map[string]func() error{
		"get":    func() error { _, err := s.Get(context.Background(), host); return err },
		"set":    func() error { return s.Set(context.Background(), host, Credential{Key: "k", Secret: "s"}) },
		"delete": func() error { return s.Delete(context.Background(), host) },
	}
	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			err := op()
			if took := time.Since(start); took > time.Second {
				t.Fatalf("call took %s, want under 1s", took)
			}
			e := errsCode(t, err, errs.CodeKeyringTimeout, errs.ExitFailure)
			if !e.Retryable || !errs.ToPayload(err).Retryable {
				t.Errorf("timeout is not retryable: %+v", e)
			}
			if e.Message != "the system keyring did not answer in 50ms" {
				t.Errorf("message = %q", e.Message)
			}
		})
	}
	if ring.has(host) {
		t.Errorf("a timed-out call fell back to writing")
	}
}

func TestCallCanceled(t *testing.T) {
	host := "erp.example.com"
	s := NewKeyringStore(newFake(t, host), KeyringOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	_, err := s.Get(ctx, host)
	if !errors.Is(err, context.Canceled) || errs.ExitCode(err) != errs.ExitInterrupted {
		t.Fatalf("err = %v, want a cancellation that exits %d", err, errs.ExitInterrupted)
	}
}

// TestKeyringStoreThroughMock runs the store over go-keyring itself, with
// the mock provider TestMain installed.
func TestKeyringStoreThroughMock(t *testing.T) {
	keyring.MockInit()
	ring := SystemKeyring()
	if _, err := ring.Get("weg-test", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get of a missing item = %v, want ErrNotFound", err)
	}
	if err := ring.Delete("weg-test", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete of a missing item = %v, want ErrNotFound", err)
	}
	s := NewKeyringStore(ring, KeyringOptions{Service: "weg-test"})
	if s.Kind() != KindKeyring {
		t.Errorf("Kind = %q", s.Kind())
	}
	checkStore(t, s, SourceKeyring, "erp.example.com", "crm.example.com")
	raw, err := ring.Get("weg-test", "erp.example.com")
	if err != nil || raw != `{"api_key":"ka2","api_secret":"sa2"}` {
		t.Errorf("stored item = %q, %v", raw, err)
	}
}

// TestKeyringFallbackError makes every keyring call fail, as a container
// with no D-Bus does: the probe reports the keyring unusable and no store
// call goes further.
func TestKeyringFallbackError(t *testing.T) {
	keyring.MockInitWithError(errors.New(`exec: "dbus-launch": executable file not found in $PATH`))
	t.Cleanup(keyring.MockInit)

	s := NewKeyringStore(SystemKeyring(), KeyringOptions{Service: "weg-test"})
	err := s.Probe(context.Background())
	e := errsCode(t, err, errs.CodeKeyringUnavailable, errs.ExitRefused)
	if want := `keyring is unusable: system keyring read: exec: "dbus-launch"`; !strings.HasPrefix(e.Error(), want) {
		t.Errorf("error = %q, want prefix %q", e.Error(), want)
	}
	err = s.Set(context.Background(), "erp.example.com", Credential{Key: "k", Secret: "hunter2"})
	wantCode(t, err, errs.CodeKeyringUnavailable, errs.ExitRefused)
}

func TestKeyringItemNotWegFormat(t *testing.T) {
	ring := newFake(t)
	ring.put("erp.example.com", "hunter2-not-json")
	_, err := NewKeyringStore(ring, KeyringOptions{}).Get(context.Background(), "erp.example.com")
	wantCode(t, err, errs.CodeKeyringFailed, errs.ExitFailure)
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error echoes the item: %v", err)
	}
}
