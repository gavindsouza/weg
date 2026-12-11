package procs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestLoadMissing(t *testing.T) {
	r, found, err := Load(t.TempDir())
	if err != nil || found || r != nil {
		t.Fatalf("Load = %v, %v, %v; want nothing", r, found, err)
	}
}

func TestUpdateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := Record{
		Socket: "/tmp/s.sock", BootID: "boot", StartedAt: "2026-01-01T00:00:00Z",
		Launcher: Group{Pid: 10, Start: 99},
		Children: []Child{{Name: "web", Pid: 11, Start: 100}, {Name: "redis"}},
	}
	err := Update(dir, func(r *Record) error {
		if r.Socket != "" || len(r.Children) != 0 {
			t.Errorf("first Update saw %+v", r)
		}
		*r = want
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, found, err := Load(dir)
	if err != nil || !found {
		t.Fatal(found, err)
	}
	if got.Version != Version || got.Socket != want.Socket || got.Launcher != want.Launcher ||
		len(got.Children) != 2 || got.Children[0] != want.Children[0] || got.Children[1].Pid != 0 {
		t.Errorf("Load = %+v", got)
	}
}

func TestRemove(t *testing.T) {
	dir := t.TempDir()
	if err := Remove(dir); err != nil {
		t.Errorf("Remove of a missing record: %v", err)
	}
	if err := Update(dir, func(*Record) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := Remove(dir); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := Load(dir); found {
		t.Error("Remove left the file")
	}
}

func TestLoadStrict(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".weg", "run")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]string{
		`{"version":1,"extra":1}`: "unknown field",
		`{"version":2}`:           "format version 2",
		`{`:                       "parse",
	} {
		if err := os.WriteFile(filepath.Join(p, "procs.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Load(dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Load(%s) = %v, want %q", body, err, want)
		}
	}
}

func TestUpdateKeepsFileOnError(t *testing.T) {
	dir := t.TempDir()
	if err := Update(dir, func(r *Record) error { r.Socket = "a"; return nil }); err != nil {
		t.Fatal(err)
	}
	err := Update(dir, func(r *Record) error { r.Socket = "b"; return errors.New("boom") })
	if err == nil {
		t.Fatal("error swallowed")
	}
	if r, _, _ := Load(dir); r == nil || r.Socket != "a" {
		t.Errorf("record changed after a failed Update: %+v", r)
	}
}

func TestUpdateConcurrent(t *testing.T) {
	dir := t.TempDir()
	const n = 20
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := Update(dir, func(r *Record) error {
				r.Children = append(r.Children, Child{Name: "c"})
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	r, _, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Children) != n {
		t.Errorf("%d children after %d concurrent Updates, want all", len(r.Children), n)
	}
}
