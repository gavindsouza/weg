package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

func writeState(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".weg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".weg", "state.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadMissing(t *testing.T) {
	dir := t.TempDir()
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s, &State{Version: 1}) {
		t.Errorf("Load of a missing file = %+v, want version 1 and nothing else", s)
	}
	if _, err := os.Stat(filepath.Join(dir, ".weg")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Load created .weg: %v", err)
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
		code    string
	}{
		{"top level", `{"version": 1, "config_hash": {}}`, `unknown field "config_hash"`, errs.CodeConfig},
		{
			"nested", `{"version": 1, "version_change": {"from": "15", "to": "16", "steps": []}}`,
			`unknown field "steps"`, errs.CodeConfig,
		},
		// The legacy file has its own code, so weg init can tell it from
		// a broken file, and the message ends with the remedy.
		{
			"legacy engine", `{"version": "1", "config_hash": "x", "apps": {}, "sites": {}}`,
			"written by the legacy engine and cannot be read here; run `weg init` to record the bench again " +
				"(the old file is kept as .weg/state.legacy.json)",
			errs.CodeLegacyState,
		},
		{"newer format", `{"version": 2}`, "format version 2", errs.CodeConfig},
		{"garbage", `{"version": `, "parse .weg/state.json", errs.CodeConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeState(t, dir, tt.content)
			s, err := Load(dir)
			if err == nil {
				t.Fatalf("Load = %+v, want an error", s)
			}
			if code := errs.ToPayload(err).Code; code != tt.code {
				t.Errorf("code = %q, want %q", code, tt.code)
			}
			if !strings.Contains(err.Error(), ".weg/state.json") || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to name the file and say %q", err, tt.want)
			}
		})
	}
}

func TestUpdateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := &State{
		Version:  1,
		Frappe:   "15",
		Sites:    []string{"a.localhost"},
		Apps:     []string{"erpnext"},
		SiteApps: map[string][]string{"a.localhost": {"erpnext"}},
		Env: &Env{
			Python:        "3.11",
			Installed:     map[string]string{"frappe": "abc"},
			NodeInstalled: map[string]string{"frappe": "abc"},
			Built:         map[string]string{"frappe": "abc"},
		},
		VersionChange: &VersionChange{
			From: "15",
			To:   "16",
			Done: []string{"backup"},
			Backups: map[string]Backup{"a.localhost": {
				Dir: "/backups/a.localhost", Database: "db.sql.gz", PublicFiles: "public.tar",
				PrivateFiles: "private.tar", SiteConfig: "site_config.json",
			}},
			Apps:              map[string]AppRef{"erpnext": {Branch: "version-15", Commit: "abc123"}},
			FlowServerExisted: true,
			AwaitingRestore:   []string{"a.localhost"},
			Completed:         true,
		},
	}
	if err := Update(dir, func(s *State) error { *s = *want; return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Load after Update = %+v, want %+v", got, want)
	}

	boom := errors.New("boom")
	err = Update(dir, func(s *State) error { s.Sites = nil; return boom })
	if !errors.Is(err, boom) {
		t.Errorf("Update with a failing fn = %v, want its error", err)
	}
	if got, _ = Load(dir); !reflect.DeepEqual(got, want) {
		t.Errorf("a failed Update changed the file: %+v", got)
	}
}

func TestUpdateHoldsTheLock(t *testing.T) {
	dir := t.TempDir()
	const writers, each = 2, 25
	var wg sync.WaitGroup
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range each {
				err := Update(dir, func(s *State) error {
					s.Sites = append(s.Sites, fmt.Sprintf("site-%d-%d", w, i))
					return nil
				})
				if err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Sites) != writers*each {
		t.Fatalf("kept %d sites, want %d", len(s.Sites), writers*each)
	}
	for w := range writers {
		for i := range each {
			if name := fmt.Sprintf("site-%d-%d", w, i); !slices.Contains(s.Sites, name) {
				t.Errorf("lost %s", name)
			}
		}
	}
}

// The lock lives under .weg/run, outside the tracked paths.
func TestUpdateLockOutsideTrackedPaths(t *testing.T) {
	dir := t.TempDir()
	if err := Update(dir, func(s *State) error { s.Frappe = "15"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".weg", "state.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf(".weg/state.lock exists after Update (err = %v)", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".weg", "run", "state.lock")); err != nil {
		t.Errorf(".weg/run/state.lock: %v", err)
	}
}

func TestForget(t *testing.T) {
	s := &State{
		Sites:    []string{"a", "b"},
		Apps:     []string{"erpnext", "hrms"},
		SiteApps: map[string][]string{"a": {"erpnext", "hrms"}, "b": {"hrms"}},
		Env: &Env{
			Installed: map[string]string{"erpnext": "1", "hrms": "2"},
			Built:     map[string]string{"hrms": "2"},
		},
	}
	s.ForgetSite("a")
	if !reflect.DeepEqual(s.Sites, []string{"b"}) || !reflect.DeepEqual(s.SiteApps, map[string][]string{"b": {"hrms"}}) {
		t.Errorf("after ForgetSite: %+v", s)
	}
	s.ForgetApp("hrms")
	if !reflect.DeepEqual(s.Apps, []string{"erpnext"}) || s.SiteApps != nil ||
		!reflect.DeepEqual(s.Env.Installed, map[string]string{"erpnext": "1"}) || len(s.Env.Built) != 0 {
		t.Errorf("after ForgetApp: %+v env %+v", s, s.Env)
	}
	s.ForgetSite("missing")
	s.ForgetApp("missing")
}
