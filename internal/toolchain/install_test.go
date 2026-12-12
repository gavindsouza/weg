package toolchain

import (
	"archive/tar"
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

const binary = "#!/bin/sh\necho installed\n"

func TestInstallWritesOnlyTheBinaryUnderHome(t *testing.T) {
	archive := tarGz(t, entry{name: "LICENSE", body: "text"}, entry{name: "devbox", body: binary})
	srv := serveTLS(t, archive)
	setPins(t, onePin(Devbox, srv.URL+"/devbox.tar.gz", sum(archive), "devbox"))
	sb := newSandbox(t)
	var progress bytes.Buffer

	got, err := Install(t.Context(), sb.env(srv.Client()), Devbox, &progress)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}

	want := filepath.Join(sb.home, ".local", "share", "weg", "tools", "bin", "devbox")
	if got != want {
		t.Errorf("Install path = %s, want %s", got, want)
	}
	if found := files(t, sb.home); !slices.Equal(found, []string{".local/share/weg/tools/bin/devbox"}) {
		t.Errorf("files under HOME = %v, want exactly BinDir/devbox", found)
	}
	assertBinary(t, want)
	if !strings.Contains(progress.String(), "Installed devbox 9.9.9 to "+want) {
		t.Errorf("progress = %q, want the installed path", progress.String())
	}
}

func TestInstallUsesXDGDataHome(t *testing.T) {
	member := "uv-x86_64-unknown-linux-gnu/uv"
	archive := tarGz(t, entry{name: "uv-x86_64-unknown-linux-gnu/", kind: tar.TypeDir},
		entry{name: "uv-x86_64-unknown-linux-gnu/uvx", body: "other"}, entry{name: "./" + member, body: binary})
	srv := serveTLS(t, archive)
	setPins(t, onePin(UV, srv.URL+"/uv.tar.gz", sum(archive), member))
	sb := newSandbox(t)
	sb.vars["XDG_DATA_HOME"] = filepath.Join(sb.root, "data")

	got, err := Install(t.Context(), sb.env(srv.Client()), UV, nil)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}

	if found := files(t, sb.root); !slices.Equal(found, []string{"data/weg/tools/bin/uv"}) {
		t.Errorf("files written = %v, want exactly $XDG_DATA_HOME/weg/tools/bin/uv", found)
	}
	assertBinary(t, got)
}

func assertBinary(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v, want 0755", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != binary {
		t.Errorf("content = %q, want the archive member", data)
	}
}

func TestInstallRefusesTamperedArchiveWithChecksumMismatch(t *testing.T) {
	archive := tarGz(t, entry{name: "devbox", body: binary})
	want := sum(archive)
	tampered := bytes.Clone(archive)
	tampered[len(tampered)/2] ^= 0x01
	srv := serveTLS(t, tampered)
	url := srv.URL + "/devbox.tar.gz"
	setPins(t, onePin(Devbox, url, want, "devbox"))
	sb := newSandbox(t)

	_, err := Install(t.Context(), sb.env(srv.Client()), Devbox, nil)

	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeChecksumMismatch {
		t.Fatalf("Install error = %v, want code %s", err, errs.CodeChecksumMismatch)
	}
	t.Logf("refused with %s: %s", e.Code, e.Message)
	if e.Exit != errs.ExitFailure {
		t.Errorf("exit = %d, want %d", e.Exit, errs.ExitFailure)
	}
	for _, part := range []string{url, "expected sha256 " + want, "got " + sum(tampered)} {
		if !strings.Contains(e.Message, part) {
			t.Errorf("message %q does not name %q", e.Message, part)
		}
	}
	if left := entries(t, sb.home); len(left) != 0 {
		t.Errorf("a refused install wrote %v under HOME", left)
	}
}

func TestInstallRefusals(t *testing.T) {
	good := tarGz(t, entry{name: "devbox", body: binary})
	tests := []struct {
		name    string
		archive []byte
		member  string
		max     int64
		want    string
	}{
		{name: "missing member", archive: good, member: "bin/devbox", want: "has no bin/devbox"},
		{
			name: "member is a symlink", member: "devbox", want: "not a regular file",
			archive: tarGz(t, entry{name: "devbox", kind: tar.TypeSymlink}),
		},
		{
			name: "member is a directory", member: "devbox", want: "not a regular file",
			archive: tarGz(t, entry{name: "devbox/", kind: tar.TypeDir}),
		},
		{
			name: "oversized body", member: "devbox", max: 64, want: "larger than weg accepts",
			archive: bytes.Repeat([]byte{0xA5}, 4096),
		},
		{
			name: "oversized member", member: "devbox", max: 1024, want: "larger than weg accepts",
			archive: tarGz(t, entry{name: "devbox", body: strings.Repeat("\x00", 8192)}),
		},
		{name: "not gzip", member: "devbox", archive: []byte("plain text"), want: "gzip"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.max > 0 {
				setMaxDownload(t, tt.max)
			}
			srv := serveTLS(t, tt.archive)
			setPins(t, onePin(Devbox, srv.URL+"/devbox.tar.gz", sum(tt.archive), tt.member))
			sb := newSandbox(t)

			_, err := Install(t.Context(), sb.env(srv.Client()), Devbox, nil)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Install error = %v, want one containing %q", err, tt.want)
			}
			if errs.ExitCode(err) != errs.ExitFailure {
				t.Errorf("exit = %d, want %d", errs.ExitCode(err), errs.ExitFailure)
			}
			if left := entries(t, sb.home); len(left) != 0 {
				t.Errorf("a refused install wrote %v under HOME", left)
			}
		})
	}
}

func TestInstallRefusesPlainHTTP(t *testing.T) {
	archive := tarGz(t, entry{name: "devbox", body: binary})
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write(archive)
	}))
	t.Cleanup(srv.Close)
	setPins(t, onePin(Devbox, srv.URL+"/devbox.tar.gz", sum(archive), "devbox"))
	sb := newSandbox(t)

	_, err := Install(t.Context(), sb.env(srv.Client()), Devbox, nil)

	if err == nil || !strings.Contains(err.Error(), "only over https") {
		t.Fatalf("Install error = %v, want an https refusal", err)
	}
	if hits != 0 {
		t.Errorf("the http server got %d requests, want none", hits)
	}
	if left := entries(t, sb.home); len(left) != 0 {
		t.Errorf("a refused install wrote %v under HOME", left)
	}
}

func TestInstallRefusesRedirectToHTTP(t *testing.T) {
	archive := tarGz(t, entry{name: "devbox", body: binary})
	plain := serveTLS(t, archive)
	plainURL := strings.Replace(plain.URL, "https://", "http://", 1)
	srv := httptest.NewTLSServer(http.RedirectHandler(plainURL+"/devbox.tar.gz", http.StatusFound))
	t.Cleanup(srv.Close)
	setPins(t, onePin(Devbox, srv.URL+"/devbox.tar.gz", sum(archive), "devbox"))
	sb := newSandbox(t)

	_, err := Install(t.Context(), sb.env(srv.Client()), Devbox, nil)

	if err == nil || !strings.Contains(err.Error(), "refusing redirect") {
		t.Fatalf("Install error = %v, want a redirect refusal", err)
	}
	if plain.hits.Load() != 0 {
		t.Errorf("the redirect target got %d requests, want none", plain.hits.Load())
	}
}

func TestInstallRefusesNixAndUnpinnedPlatforms(t *testing.T) {
	sb := newSandbox(t)
	_, err := Install(t.Context(), sb.env(nil), Nix, nil)
	if errs.ExitCode(err) != errs.ExitUsage || !strings.Contains(err.Error(), "does not install nix") {
		t.Errorf("Install(nix) = %v, want a usage error", err)
	}

	e := sb.env(nil)
	e.GOOS = "windows"
	_, err = Install(t.Context(), e, UV, nil)
	if err == nil || !strings.Contains(err.Error(), "no uv release pinned for windows/amd64") {
		t.Errorf("Install(uv on windows) = %v, want a refusal naming the platform", err)
	}
	var ee *errs.Error
	if !errors.As(err, &ee) || !strings.Contains(ee.Hint, uvInstall) {
		t.Errorf("hint = %v, want the upstream uv command", err)
	}
	if left := entries(t, sb.home); len(left) != 0 {
		t.Errorf("a refused install wrote %v under HOME", left)
	}
}

func TestInstallRefusesWithoutHome(t *testing.T) {
	archive := tarGz(t, entry{name: "devbox", body: binary})
	srv := serveTLS(t, archive)
	setPins(t, onePin(Devbox, srv.URL+"/devbox.tar.gz", sum(archive), "devbox"))
	sb := newSandbox(t)
	sb.vars["HOME"] = "relative"

	if _, err := Install(t.Context(), sb.env(srv.Client()), Devbox, nil); err == nil {
		t.Fatal("Install without an absolute HOME succeeded")
	}
	if srv.hits.Load() != 0 {
		t.Errorf("Install downloaded with nowhere to write")
	}
}

func TestInstallRefusesAnErrorStatus(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	setPins(t, onePin(Devbox, srv.URL+"/devbox.tar.gz", sum(nil), "devbox"))
	sb := newSandbox(t)

	_, err := Install(t.Context(), sb.env(srv.Client()), Devbox, nil)

	if err == nil || !strings.Contains(err.Error(), "answered 404") {
		t.Fatalf("Install error = %v, want the status named", err)
	}
	if left := entries(t, sb.home); len(left) != 0 {
		t.Errorf("a refused install wrote %v under HOME", left)
	}
}
