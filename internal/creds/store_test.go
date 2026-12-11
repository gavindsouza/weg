package creds

import (
	"context"
	"errors"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

// checkStore runs the contract every Store keeps: hosts are independent,
// a later Set replaces an earlier one, and a missing host is not found.
// It leaves a with key "ka2" and b deleted.
func checkStore(t *testing.T, s Store, source Source, a, b string) {
	t.Helper()
	ctx := context.Background()
	wantNotFound(t, s, a)
	for _, step := range []struct {
		host string
		c    Credential
	}{
		{a, Credential{Key: "ka", Secret: "sa"}},
		{b, Credential{Key: "kb", Secret: "sb"}},
		{a, Credential{Key: "ka2", Secret: "sa2"}},
	} {
		if err := s.Set(ctx, step.host, step.c); err != nil {
			t.Fatalf("Set %s: %v", step.host, err)
		}
	}
	wantCredential(t, s, a, "ka2", "sa2", source)
	wantCredential(t, s, b, "kb", "sb", source)
	if err := s.Delete(ctx, b); err != nil {
		t.Fatalf("Delete %s: %v", b, err)
	}
	wantNotFound(t, s, b)
	if err := s.Delete(ctx, b); !errors.Is(err, ErrNotFound) {
		t.Errorf("second Delete = %v, want ErrNotFound", err)
	}
	wantCredential(t, s, a, "ka2", "sa2", source)
}

func wantCredential(t *testing.T, s Store, host, key, secret string, source Source) {
	t.Helper()
	got, err := s.Get(context.Background(), host)
	if err != nil || got.Key != key || got.Secret.Reveal() != secret || got.Source != source {
		t.Errorf("Get %s = %+v, %v; want key %q from %s", host, got, err, key, source)
	}
}

func wantNotFound(t *testing.T, s Store, host string) {
	t.Helper()
	_, err := s.Get(context.Background(), host)
	wantCode(t, err, errs.CodeNoCredentials, errs.ExitFailure)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("Get %s = %v, want ErrNotFound", host, err)
	}
}

// wantCode fails the test unless err is an *errs.Error with the given code
// and exit status.
func wantCode(t *testing.T, err error, code string, exit int) {
	t.Helper()
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != code || e.Exit != exit {
		t.Fatalf("err = %v, want errs code %q exit %d", err, code, exit)
	}
}

// errsCode is wantCode that returns the *errs.Error.
func errsCode(t *testing.T, err error, code string, exit int) *errs.Error {
	t.Helper()
	wantCode(t, err, code, exit)
	var e *errs.Error
	errors.As(err, &e)
	return e
}
