package credtoml

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/gavindsouza/weg/internal/errs"
)

// prePhaseFile is the global credentials file exactly as the previous phase
// writes it for two hosts.
const prePhaseFile = "[site]\n" +
	"  [site.\"crm.example.com\"]\n" +
	"    api_key = \"\"\n" +
	"    api_secret = \"\"\n" +
	"    username = \"u\"\n" +
	"    password = \"p\"\n" +
	"  [site.\"erp.example.com\"]\n" +
	"    api_key = \"k1\"\n" +
	"    api_secret = \"s1\"\n" +
	"    username = \"\"\n" +
	"    password = \"\"\n"

func credPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "weg", "credentials.toml")
}

func writeFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
}

func put(e Entry) func(Entry, bool) (Entry, bool, error) {
	return func(Entry, bool) (Entry, bool, error) { return e, true, nil }
}

func remove(Entry, bool) (Entry, bool, error) { return Entry{}, false, nil }

func mustRead(t *testing.T, path string) File {
	t.Helper()
	f, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func configError(t *testing.T, err error) *errs.Error {
	t.Helper()
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeConfig {
		t.Fatalf("err = %v, want an errs %q error", err, errs.CodeConfig)
	}
	return e
}

func TestReadMissingFileIsEmpty(t *testing.T) {
	f := mustRead(t, credPath(t))
	if f.Store != "" || len(f.Sites) != 0 {
		t.Errorf("Read of a missing file = %+v, want empty", f)
	}
}

func TestUpdateSiteKeepsOtherHosts(t *testing.T) {
	path := credPath(t)
	writeFile(t, path, prePhaseFile, 0o600)

	added := Entry{APIKey: "k2", APISecret: "s2", Store: StoreFile}
	if err := UpdateSite(path, "new.example.com", put(added)); err != nil {
		t.Fatal(err)
	}
	f := mustRead(t, path)
	if got := f.Sites["erp.example.com"]; got != (Entry{APIKey: "k1", APISecret: "s1"}) {
		t.Errorf("erp entry = %+v, want it unchanged", got)
	}
	if got := f.Sites["crm.example.com"]; got != (Entry{Username: "u", Password: "p"}) {
		t.Errorf("crm entry = %+v, want it unchanged", got)
	}
	if got := f.Sites["new.example.com"]; got != added {
		t.Errorf("new entry = %+v", got)
	}

	if err := UpdateSite(path, "erp.example.com", remove); err != nil {
		t.Fatal(err)
	}
	f = mustRead(t, path)
	if _, ok := f.Sites["erp.example.com"]; ok {
		t.Errorf("erp entry survived removal: %+v", f.Sites)
	}
	if len(f.Sites) != 2 {
		t.Errorf("sites after removal = %+v, want crm and new", f.Sites)
	}
}

func TestUpdateSitePassesOldEntry(t *testing.T) {
	path := credPath(t)
	writeFile(t, path, prePhaseFile, 0o600)
	var seen Entry
	var seenFound bool
	err := UpdateSite(path, "erp.example.com", func(old Entry, found bool) (Entry, bool, error) {
		seen, seenFound = old, found
		return old, true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !seenFound || seen.APIKey != "k1" {
		t.Errorf("fn got (%+v, %v), want the erp entry", seen, seenFound)
	}
	err = UpdateSite(path, "absent.example.com", func(old Entry, found bool) (Entry, bool, error) {
		seenFound = found
		return Entry{}, false, nil
	})
	if err != nil || seenFound {
		t.Errorf("absent host: err = %v, found = %v", err, seenFound)
	}
}

func TestUpdateSiteFnErrorWritesNothing(t *testing.T) {
	path := credPath(t)
	writeFile(t, path, prePhaseFile, 0o600)
	boom := errors.New("boom")
	err := UpdateSite(path, "erp.example.com", func(Entry, bool) (Entry, bool, error) { return Entry{}, true, boom })
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != prePhaseFile {
		t.Errorf("file changed to %q", got)
	}
}

func TestUpdateSiteKeepsCloudTables(t *testing.T) {
	path := credPath(t)
	writeFile(t, path, "store = \"keyring\"\n\n[cloud.frappe]\ntoken = \"a:b\"\n", 0o600)

	if err := UpdateSite(path, "erp.example.com", put(Entry{APIKey: "k", Store: StoreKeyring})); err != nil {
		t.Fatal(err)
	}
	if err := UpdateSite(path, "erp.example.com", remove); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if _, err := toml.Decode(string(data), &m); err != nil {
		t.Fatal(err)
	}
	cloud, _ := m["cloud"].(map[string]any)
	frappe, _ := cloud["frappe"].(map[string]any)
	if frappe["token"] != "a:b" {
		t.Errorf("cloud table lost: %v", m)
	}
	if m["store"] != StoreKeyring {
		t.Errorf("store = %v, want keyring", m["store"])
	}
	if mustRead(t, path).Store != StoreKeyring {
		t.Error("Read lost the default store")
	}
}

// TestUpdateSiteConcurrentWriters saves four hosts from four goroutines, each
// through its own UpdateSite calls and lock descriptors. Every host must end
// with all of its own updates.
func TestUpdateSiteConcurrentWriters(t *testing.T) {
	const writers, rounds = 4, 50
	path := credPath(t)
	var wg sync.WaitGroup
	errc := make(chan error, writers)
	for w := range writers {
		host := fmt.Sprintf("h%d.example.com", w)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range rounds {
				err := UpdateSite(path, host, func(old Entry, _ bool) (Entry, bool, error) {
					n, _ := strconv.Atoi(old.APIKey)
					return Entry{APIKey: strconv.Itoa(n + 1), APISecret: "s"}, true, nil
				})
				if err != nil {
					errc <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errc)
	for err := range errc {
		t.Fatal(err)
	}
	f := mustRead(t, path)
	for w := range writers {
		host := fmt.Sprintf("h%d.example.com", w)
		if got := f.Sites[host].APIKey; got != strconv.Itoa(rounds) {
			t.Errorf("%s count = %q, want %d (an update was lost)", host, got, rounds)
		}
	}
}

func TestSetStore(t *testing.T) {
	path := credPath(t)
	writeFile(t, path, prePhaseFile, 0o600)
	if err := SetStore(path, StoreKeyring); err != nil {
		t.Fatal(err)
	}
	f := mustRead(t, path)
	if f.Store != StoreKeyring || len(f.Sites) != 2 {
		t.Errorf("after SetStore: %+v", f)
	}
	if err := SetStore(path, ""); err != nil {
		t.Fatal(err)
	}
	if f := mustRead(t, path); f.Store != "" || len(f.Sites) != 2 {
		t.Errorf("after clearing the store: %+v", f)
	}
	_ = configError(t, SetStore(path, "vault"))
}

func TestReadPrePhaseFile(t *testing.T) {
	path := credPath(t)
	writeFile(t, path, prePhaseFile, 0o600)
	f := mustRead(t, path)
	if f.Store != "" {
		t.Errorf("default store = %q, want empty", f.Store)
	}
	want := map[string]Entry{
		"erp.example.com": {APIKey: "k1", APISecret: "s1"},
		"crm.example.com": {Username: "u", Password: "p"},
	}
	if len(f.Sites) != len(want) {
		t.Fatalf("sites = %+v, want %+v", f.Sites, want)
	}
	for host, e := range want {
		if f.Sites[host] != e {
			t.Errorf("%s = %+v, want %+v", host, f.Sites[host], e)
		}
	}
}

func TestReadRejectsUnknownEntryKey(t *testing.T) {
	path := credPath(t)
	writeFile(t, path, prePhaseFile+"    token = \"hidden-value\"\n", 0o600)
	_, err := Read(path)
	e := configError(t, err)
	if !strings.Contains(e.Error(), "erp.example.com") || !strings.Contains(e.Error(), `"token"`) {
		t.Errorf("error %q does not name the host and key", e.Error())
	}
	if strings.Contains(e.Error(), "hidden-value") {
		t.Errorf("error %q quotes the value", e.Error())
	}
	if err := UpdateSite(path, "x.example.com", put(Entry{APIKey: "k"})); err == nil {
		t.Error("UpdateSite rewrote a file with an unknown key")
	}
}

func TestReadRejectsUnknownStore(t *testing.T) {
	for name, content := range map[string]string{
		"entry":   "[site.\"erp.example.com\"]\napi_key = \"k\"\nstore = \"vault-secret\"\n",
		"default": "store = \"vault-secret\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := credPath(t)
			writeFile(t, path, content, 0o600)
			_, err := Read(path)
			e := configError(t, err)
			if strings.Contains(e.Error(), "vault-secret") {
				t.Errorf("error %q quotes the value", e.Error())
			}
			if name == "entry" && !strings.Contains(e.Error(), "erp.example.com") {
				t.Errorf("error %q does not name the host", e.Error())
			}
		})
	}
	err := UpdateSite(credPath(t), "erp.example.com", put(Entry{APIKey: "k", Store: "vault"}))
	_ = configError(t, err)
}

func TestReadIgnoresUnknownTopLevelTables(t *testing.T) {
	path := credPath(t)
	writeFile(t, path, "[cloud.frappe]\ntoken = \"a:b\"\n\n"+prePhaseFile, 0o600)
	if f := mustRead(t, path); len(f.Sites) != 2 {
		t.Errorf("sites = %+v, want two", f.Sites)
	}
}

// TestParseErrorHidesContent feeds files whose broken line holds a secret.
// The TOML library quotes such values in its own error text, which the first
// two cases confirm, so the codec must not pass that text on.
func TestParseErrorHidesContent(t *testing.T) {
	const head = "[site.\"erp.example.com\"]\napi_key = \"k\"\n"
	cases := []struct {
		name, secret, line string
		libraryQuotes      bool
		wantLine           bool
	}{
		{"bare word", "trueSecretValue", "api_secret = trueSecretValue\n", true, true},
		{"digits", "000482133719", "api_secret = 000482133719\n", true, true},
		{"unterminated", "s3cr3t-api-value", "api_secret = \"s3cr3t-api-value\n", false, true},
		{"wrong type", "s3cr3t-api-value", "api_secret = [\"s3cr3t-api-value\"]\n", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			content := head + tc.line
			path := credPath(t)
			writeFile(t, path, content, 0o600)

			var m File
			_, rawErr := toml.Decode(content, &m)
			if rawErr == nil {
				t.Fatal("the sample decodes; it does not exercise a failure")
			}
			if tc.libraryQuotes && !strings.Contains(rawErr.Error(), tc.secret) {
				t.Fatalf("the library error %q no longer quotes the value; pick a sample that does", rawErr)
			}

			_, err := Read(path)
			e := configError(t, err)
			if strings.Contains(e.Error(), tc.secret) || strings.Contains(e.Hint, tc.secret) {
				t.Errorf("error %q leaks the secret", e.Error())
			}
			if tc.wantLine && !strings.Contains(e.Error(), "near line 3") {
				t.Errorf("error %q does not give the line", e.Error())
			}
			err = UpdateSite(path, "x.example.com", put(Entry{APIKey: "k"}))
			if err == nil || strings.Contains(err.Error(), tc.secret) {
				t.Errorf("UpdateSite err = %v, want a refusal without the secret", err)
			}
			got, rerr := os.ReadFile(path)
			if rerr != nil || string(got) != content {
				t.Errorf("unparsable file was changed: %q", got)
			}
		})
	}
}

func TestNewAndLooseFilesBecome0600(t *testing.T) {
	newPath := credPath(t)
	loosePath := credPath(t)
	writeFile(t, loosePath, prePhaseFile, 0o644)
	dir := t.TempDir()
	writeFile(t, exportPath(dir), "[auth]\napi_key = \"k\"\n", 0o644)

	steps := map[string]func() error{
		newPath:         func() error { return UpdateSite(newPath, "a.example.com", put(Entry{APIKey: "k"})) },
		loosePath:       func() error { return SetStore(loosePath, StoreFile) },
		exportPath(dir): func() error { return WriteExport(dir, Entry{APIKey: "k2", APISecret: "s2"}) },
	}
	for path, step := range steps {
		if err := step(); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %o, want 600", path, info.Mode().Perm())
		}
	}
}

func TestExportRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if _, found, err := ReadExport(dir); err != nil || found {
		t.Fatalf("missing export file: found = %v, err = %v", found, err)
	}
	writeFile(t, exportPath(dir), "[cloud.frappe]\ntoken = \"a:b\"\n", 0o600)
	if _, found, err := ReadExport(dir); err != nil || found {
		t.Fatalf("export file without [auth]: found = %v, err = %v", found, err)
	}

	want := Entry{APIKey: "k", APISecret: "s"}
	if err := WriteExport(dir, want); err != nil {
		t.Fatal(err)
	}
	got, found, err := ReadExport(dir)
	if err != nil || !found || got != want {
		t.Fatalf("ReadExport = %+v, %v, %v; want %+v", got, found, err, want)
	}
	data, err := os.ReadFile(exportPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if _, err = toml.Decode(string(data), &m); err != nil {
		t.Fatal(err)
	}
	cloud, _ := m["cloud"].(map[string]any)
	frappe, _ := cloud["frappe"].(map[string]any)
	if frappe["token"] != "a:b" {
		t.Errorf("cloud token lost: %v", m)
	}

	writeFile(t, exportPath(dir), "[auth]\napi_key = \"k\"\nextra = \"v\"\n", 0o600)
	_, _, err = ReadExport(dir)
	if e := configError(t, err); !strings.Contains(e.Error(), `"extra"`) {
		t.Errorf("error %q does not name the key", e.Error())
	}
}

// The export's .weg directory is in the work tree the clone commits, so a
// write there leaves nothing behind but the credentials file itself.
func TestWriteExportLeavesOnlyTheCredentialsFile(t *testing.T) {
	dir := t.TempDir()
	if err := WriteExport(dir, Entry{APIKey: "k", APISecret: "s"}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(exportPath(dir)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 1 || names[0] != "credentials.toml" {
		t.Errorf(".weg holds %q, want only credentials.toml", names)
	}
}

// prePhaseExport is an export's credentials file exactly as the previous
// phase writes it.
const prePhaseExport = "[auth]\n  api_key = \"k\"\n  api_secret = \"s\"\n  username = \"\"\n  password = \"\"\n"

func TestExportReadsPrePhaseFile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, exportPath(dir), prePhaseExport, 0o600)
	got, found, err := ReadExport(dir)
	if err != nil || !found || got != (Entry{APIKey: "k", APISecret: "s"}) {
		t.Errorf("ReadExport = %+v, %v, %v", got, found, err)
	}
}

func TestWriteExportWritesThePrePhaseShape(t *testing.T) {
	dir := t.TempDir()
	if err := WriteExport(dir, Entry{APIKey: "k", APISecret: "s"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exportPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != prePhaseExport {
		t.Errorf("WriteExport wrote %d bytes that differ from the previous phase's %d", len(data), len(prePhaseExport))
	}
}
