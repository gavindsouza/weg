package creds

// These tests carry the behaviour of the remote engine's credential tests,
// under the same names, onto the Manager that replaces them. The one named
// after the engine's deleted global credentials type is
// TestCredentialsFileRoundTrip.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/credtoml"
)

func TestCredentialsSaveAndLoad(t *testing.T) {
	m, _ := newManager(t, headlessEnv, trapKeyring{t})
	dir := t.TempDir()
	if err := m.SaveExport(dir, "test-api-key", "test-api-secret"); err != nil {
		t.Fatalf("SaveExport: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, ".weg", fileName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("export credentials file = %v, %v; want mode 0600", info, err)
	}
	wantLookup(t, m, Request{ExportDir: dir}, "test-api-key", "test-api-secret", SourceExport)
}

func TestCredentialsFromEnv(t *testing.T) {
	m, _ := newManager(t, with(headlessEnv, EnvKeyVar, "env-api-key", EnvSecretVar, "env-api-secret"), trapKeyring{t})
	wantLookup(t, m, Request{ExportDir: t.TempDir()}, "env-api-key", "env-api-secret", SourceEnv)
}

func TestCredentialsPriority(t *testing.T) {
	m, _ := newManager(t, with(headlessEnv, EnvKeyVar, "env-key", EnvSecretVar, "env-secret"), trapKeyring{t})
	dir := t.TempDir()
	if err := m.SaveExport(dir, "local-key", "local-secret"); err != nil {
		t.Fatal(err)
	}
	wantLookup(t, m, Request{ExportDir: dir}, "env-key", "env-secret", SourceEnv)
}

func TestCredentialsFileRoundTrip(t *testing.T) {
	ctx := context.Background()
	m, path := newManager(t, headlessEnv, trapKeyring{t})
	const host = "mysite.frappe.cloud"
	s, err := m.Save(ctx, host, "global-key", "global-secret")
	if err != nil || s.Store != KindFile {
		t.Fatalf("Save = %+v, %v; want the file", s, err)
	}
	if want := "Credentials for " + host + " saved in " + path + " (readable only by you)"; s.String() != want {
		t.Errorf("Saved = %q, want %q", s, want)
	}
	if loc := m.Where(host, ""); loc != (Location{Host: host, Source: SourceFile, Path: path}) {
		t.Errorf("Where = %+v", loc)
	}
	wantLookup(t, m, Request{Host: host}, "global-key", "global-secret", SourceFile)
	r, err := m.Delete(ctx, host)
	if err != nil || !r.File {
		t.Fatalf("Delete = %+v, %v", r, err)
	}
	if loc := m.Where(host, ""); loc.Source != SourceNone || loc.String() != "No credentials stored for "+host {
		t.Errorf("Where after Delete = %+v (%s)", loc, loc)
	}
	_, err = m.Lookup(ctx, Request{Host: host})
	wantCode(t, err, errs.CodeNoCredentials, errs.ExitUsage)
}

const cloudTable = "[cloud.frappe]\ntoken = \"a:b\"\n"

func wantCloudToken(t *testing.T, path, when string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `token = "a:b"`) {
		t.Errorf("cloud token lost %s:\n%s", when, data)
	}
}

func TestCredentialSavesKeepCloudTokens(t *testing.T) {
	ctx := context.Background()
	m, path := newManager(t, headlessEnv, trapKeyring{t})
	writeCreds(t, path, cloudTable)
	if _, err := m.Save(ctx, hostA, "k", "s"); err != nil {
		t.Fatal(err)
	}
	wantCloudToken(t, path, "after save")
	if e, _ := record(t, path, hostA); e.APIKey != "k" {
		t.Errorf("site entry = %+v", e)
	}
	if _, err := m.Delete(ctx, hostA); err != nil {
		t.Fatal(err)
	}
	wantCloudToken(t, path, "after remove")
	if _, ok := record(t, path, hostA); ok {
		t.Error("site entry not removed")
	}

	dir := t.TempDir()
	local := filepath.Join(dir, ".weg", fileName)
	writeCreds(t, local, cloudTable)
	if err := m.SaveExport(dir, "lk", "ls"); err != nil {
		t.Fatal(err)
	}
	wantCloudToken(t, local, "after an export save")
	if e, ok, err := credtoml.ReadExport(dir); err != nil || !ok || e.APIKey != "lk" {
		t.Errorf("export auth = %+v, %v, %v", e, ok, err)
	}
}
