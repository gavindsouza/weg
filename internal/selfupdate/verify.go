package selfupdate

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
)

// The release assets, named as .goreleaser.yaml and the release workflow
// name them.
func checksumsName(version string) string { return "weg_" + version + "_checksums.txt" }

func bundleName(version string) string { return "weg_" + version + "_attestation.sigstore.json" }

func archiveName(version, goos, goarch string) string {
	return "weg_" + version + "_" + goos + "_" + goarch + ".tar.gz"
}

// asset returns the download URL of the release asset name.
func (r release) asset(name string) (string, error) {
	u, ok := r.Assets[name]
	if !ok {
		return "", errs.Failure(errs.CodeFailure,
			fmt.Sprintf("release %s has no %s; nothing was replaced", r.Tag, name), nil)
	}
	return u, nil
}

// fetchVerified downloads the archive for env's platform and returns it
// once its sha256 matches its line in the release's checksums file.
func fetchVerified(ctx context.Context, env Env, rel release, current string, progress io.Writer) ([]byte, error) {
	name := archiveName(rel.Version, env.GOOS, env.GOARCH)
	archiveURL, err := rel.asset(name)
	if err != nil {
		return nil, err
	}
	sumsURL, err := rel.asset(checksumsName(rel.Version))
	if err != nil {
		return nil, err
	}
	agent := "weg/" + current
	sums, err := get(ctx, env.HTTP, request{url: sumsURL, agent: agent, limit: maxChecksums})
	if err != nil {
		return nil, err
	}
	want, ok := checksumFor(sums, name)
	if !ok {
		return nil, errs.Failure(errs.CodeChecksumMismatch,
			"the release's checksums file has no line for "+name+"; nothing was replaced", nil)
	}
	note(progress, "Downloading %s\n", archiveURL)
	h := sha256.New()
	archive, err := get(ctx, env.HTTP, request{url: archiveURL, agent: agent, limit: maxArchive, sum: h})
	if err != nil {
		return nil, err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return nil, errs.Failure(errs.CodeChecksumMismatch, fmt.Sprintf(
			"checksum mismatch for %s: expected sha256 %s, got %s; nothing was replaced", name, want, got), nil)
	}
	note(progress, "checksum verified: this proves an intact download, not its origin\n")
	return archive, nil
}

// checksumFor finds name's sha256 in a sha256sum-style checksums file.
func checksumFor(sums []byte, name string) (string, bool) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			return strings.ToLower(fields[0]), true
		}
	}
	return "", false
}

// extractWeg returns the regular file weg from a tar.gz release archive.
func extractWeg(archive []byte) ([]byte, error) {
	fail := func(err error) error {
		return errs.Failure(errs.CodeFailure, "unpack the release archive; nothing was replaced", err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fail(fmt.Errorf("gzip: %w", err))
	}
	tr := tar.NewReader(zr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fail(errors.New("the archive has no weg"))
		}
		if err != nil {
			return nil, fail(fmt.Errorf("tar: %w", err))
		}
		if path.Clean(hdr.Name) != "weg" {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, fail(errors.New("weg in the archive is not a regular file"))
		}
		if hdr.Size > maxArchive {
			return nil, fail(fmt.Errorf("weg is %w (%d bytes)", errTooLarge, maxArchive))
		}
		data, err := readCapped(tr, maxArchive)
		if err != nil {
			return nil, fail(err)
		}
		return data, nil
	}
}

// note writes a progress line. Progress is best effort, so a failed write
// does not stop an update.
func note(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
