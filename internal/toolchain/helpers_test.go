package toolchain

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
)

// entry is one member of a test archive.
type entry struct {
	name string
	body string
	kind byte
}

func tarGz(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		kind := e.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		hdr := &tar.Header{Name: e.name, Mode: 0o755, Typeflag: kind}
		if kind == tar.TypeReg {
			hdr.Size = int64(len(e.body))
		}
		if kind == tar.TypeSymlink {
			hdr.Linkname = "/etc/passwd"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if kind == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sum(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// server serves body at every path over TLS and counts the requests.
type server struct {
	*httptest.Server
	hits atomic.Int64
}

func serveTLS(t *testing.T, body []byte) *server {
	t.Helper()
	s := &server{}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.hits.Add(1)
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.Close)
	return s
}

// setPins replaces the pinned releases for one test.
func setPins(t *testing.T, p map[Tool]Pin) {
	t.Helper()
	old := pins
	pins = p
	t.Cleanup(func() { pins = old })
}

func setMaxDownload(t *testing.T, n int64) {
	t.Helper()
	old := maxDownload
	maxDownload = n
	t.Cleanup(func() { maxDownload = old })
}

func onePin(t Tool, url, sha, member string) map[Tool]Pin {
	p := make(map[Tool]Pin, 1)
	p[t] = Pin{
		Version: "9.9.9",
		Assets:  map[string]Asset{"linux/amd64": {URL: url, SHA256: sha, Member: member}},
	}
	return p
}

// sandbox is a fake machine rooted in a temp dir. Stat never reaches a path
// outside it, so no test can see the host's /nix or tools.
type sandbox struct {
	root    string
	home    string
	vars    map[string]string
	outside []string
	looked  []string
	onPath  map[string]string
}

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.Mkdir(home, 0o755); err != nil {
		t.Fatal(err)
	}
	return &sandbox{
		root:   root,
		home:   home,
		vars:   map[string]string{"HOME": home, "PATH": "/usr/bin:/bin"},
		onPath: map[string]string{},
	}
}

func (s *sandbox) env(client *http.Client) Env {
	return Env{
		Getenv: func(k string) string { return s.vars[k] },
		LookPath: func(name string) (string, error) {
			s.looked = append(s.looked, name)
			if p, ok := s.onPath[name]; ok {
				return p, nil
			}
			return "", errors.New("not on PATH")
		},
		Stat: func(p string) (fs.FileInfo, error) {
			if !strings.HasPrefix(p, s.root+string(filepath.Separator)) {
				s.outside = append(s.outside, p)
				return nil, fs.ErrNotExist
			}
			return os.Stat(p)
		},
		HTTP:   client,
		GOOS:   "linux",
		GOARCH: "amd64",
	}
}

func (s *sandbox) setenv(k, v string) error {
	s.vars[k] = v
	return nil
}

// files lists every entry below dir, directories included, relative to it.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if !d.IsDir() {
			out = append(out, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// entries lists everything below dir, directories included.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != dir {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func writeExec(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}
