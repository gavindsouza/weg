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

	"github.com/gavindsouza/weg/internal/files/credtoml"
)

func TestFileStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "weg", "credentials.toml")
	s := NewFileStore(path)
	if s.Kind() != KindFile {
		t.Errorf("Kind = %q", s.Kind())
	}
	a, b := "erp.example.com", "crm.example.com"
	checkStore(t, s, SourceFile, a, b)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v, want 0600", info.Mode(), err)
	}
	f, err := credtoml.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]credtoml.Entry{a: {APIKey: "ka2", APISecret: "sa2", Store: credtoml.StoreFile}}
	if len(f.Sites) != 1 || f.Sites[a] != want[a] {
		t.Errorf("sites = %+v, want %+v", f.Sites, want)
	}
}

// TestFileStoreOlderEntries reads entries written before stores were
// recorded, and one recorded as held in the keyring.
func TestFileStoreOlderEntries(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "credentials.toml")
	content := "[site]\n" +
		"  [site.\"erp.example.com\"]\n" +
		"    api_key = \"k1\"\n    api_secret = \"s1\"\n    username = \"\"\n    password = \"\"\n" +
		"  [site.\"crm.example.com\"]\n" +
		"    api_key = \"\"\n    api_secret = \"\"\n    username = \"u\"\n    password = \"p\"\n" +
		"  [site.\"ring.example.com\"]\n    store = \"keyring\"\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewFileStore(path)
	if got, err := s.Get(ctx, "erp.example.com"); err != nil || got.Key != "k1" || got.Secret.Reveal() != "s1" {
		t.Errorf("older entry = %+v, %v", got, err)
	}
	for _, host := range []string{"crm.example.com", "ring.example.com"} {
		if _, err := s.Get(ctx, host); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get %s = %v, want ErrNotFound", host, err)
		}
	}
	// Logging in again records the file store and keeps the other fields.
	if err := s.Set(ctx, "crm.example.com", Credential{Key: "k2", Secret: "s2"}); err != nil {
		t.Fatal(err)
	}
	f, err := credtoml.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	wantCRM := credtoml.Entry{APIKey: "k2", APISecret: "s2", Username: "u", Password: "p", Store: credtoml.StoreFile}
	if f.Sites["crm.example.com"] != wantCRM {
		t.Errorf("crm entry = %+v, want %+v", f.Sites["crm.example.com"], wantCRM)
	}
	if f.Sites["ring.example.com"].Store != credtoml.StoreKeyring || f.Sites["erp.example.com"].APIKey != "k1" {
		t.Errorf("other entries changed: %+v", f.Sites)
	}
}

// TestFileStoreConcurrentHosts saves different hosts from many writers at
// once; every host survives.
func TestFileStoreConcurrentHosts(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "credentials.toml")
	const writers, rounds = 4, 10
	var wg sync.WaitGroup
	errc := make(chan error, writers*rounds)
	for w := range writers {
		wg.Go(func() {
			s := NewFileStore(path)
			for r := range rounds {
				host := fmt.Sprintf("site%d.example.com", w)
				errc <- s.Set(ctx, host, Credential{Key: fmt.Sprintf("k%d-%d", w, r), Secret: "s"})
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
	s := NewFileStore(path)
	for w := range writers {
		host := fmt.Sprintf("site%d.example.com", w)
		got, err := s.Get(ctx, host)
		if err != nil || got.Key != fmt.Sprintf("k%d-%d", w, rounds-1) {
			t.Errorf("%s = %+v, %v, want its last write", host, got, err)
		}
	}
}

func TestFileStoreErrorsHoldNoSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	if err := os.WriteFile(path, []byte("[site.\"a\"]\napi_secret = \"hunter2\nbroken"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := NewFileStore(path).Get(context.Background(), "a")
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("err = %v, want an error without the secret", err)
	}
}
