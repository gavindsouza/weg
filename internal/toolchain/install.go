package toolchain

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// maxDownload caps both the archive and the binary inside it. Tests lower it.
var maxDownload int64 = 256 << 20

// Install downloads the pinned release of t for e's platform, checks its
// sha256, and writes the binary it holds to BinDir. It returns the path of
// the installed binary. Only devbox and uv can be installed. Nothing is
// written until the checksum matches, and nothing but BinDir and the binary
// in it is ever written.
func Install(ctx context.Context, e Env, t Tool, progress io.Writer) (string, error) {
	if progress == nil {
		progress = io.Discard
	}
	if t == Nix {
		return "", errs.Usage(errs.CodeUsage, "weg does not install nix").WithHint(NixHint())
	}
	pin, asset, ok := pinned(t, e)
	if !ok {
		return "", errs.Failure(errs.CodeFailure,
			fmt.Sprintf("weg has no %s release pinned for %s/%s", t, e.GOOS, e.GOARCH), nil).
			WithHint(ManualHint(t))
	}
	bin, err := BinDir(e.Getenv)
	if err != nil {
		return "", err
	}
	note(progress, "Downloading %s %s from %s\n", t, pin.Version, asset.URL)
	archive, err := download(ctx, e.HTTP, asset)
	if err != nil {
		return "", err
	}
	data, err := extract(archive, asset)
	if err != nil {
		return "", err
	}
	if err := fsutil.MkdirAll(bin); err != nil {
		return "", err
	}
	dest := filepath.Join(bin, string(t))
	if err := fsutil.AtomicWrite(dest, data, 0o755); err != nil {
		return "", err
	}
	note(progress, "Installed %s %s to %s\n", t, pin.Version, dest)
	return dest, nil
}

// note writes a progress line. Progress is best effort, so a failed write
// does not stop an install.
func note(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

// download fetches asset over https, refusing any redirect away from it,
// and returns the body once its sha256 matches the pin.
func download(ctx context.Context, client *http.Client, asset Asset) (body []byte, err error) {
	if err = requireHTTPS(asset.URL); err != nil {
		return nil, err
	}
	if client == nil {
		client = http.DefaultClient
	}
	c := *client
	c.CheckRedirect = httpsRedirects
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "build request for "+asset.URL, err)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "download "+asset.URL, err)
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil && err == nil {
			err = errs.Failure(errs.CodeFailure, "download "+asset.URL, cerr)
		}
	}()
	h := sha256.New()
	if body, err = readBody(resp, h, asset.URL); err != nil {
		return nil, err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != asset.SHA256 {
		return nil, errs.Failure(errs.CodeChecksumMismatch, fmt.Sprintf(
			"checksum mismatch for %s: expected sha256 %s, got %s; nothing was installed",
			asset.URL, asset.SHA256, got), nil)
	}
	return body, nil
}

// readBody reads at most maxDownload bytes of a 200 response into memory,
// hashing them into h as they arrive.
func readBody(resp *http.Response, h hash.Hash, rawURL string) ([]byte, error) {
	if resp.StatusCode != http.StatusOK {
		return nil, errs.Failure(errs.CodeFailure,
			fmt.Sprintf("download %s: the server answered %s", rawURL, resp.Status), nil)
	}
	body, err := readCapped(io.TeeReader(resp.Body, h))
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "download "+rawURL, err)
	}
	return body, nil
}

var errTooLarge = errors.New("larger than weg accepts")

// readCapped reads r to the end, failing once it passes maxDownload bytes.
func readCapped(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxDownload+1))
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	if int64(len(data)) > maxDownload {
		return nil, fmt.Errorf("%w (%d bytes)", errTooLarge, maxDownload)
	}
	return data, nil
}

func requireHTTPS(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errs.Failure(errs.CodeFailure, "parse download URL "+raw, err)
	}
	if u.Scheme != "https" || u.Host == "" {
		return errs.Failure(errs.CodeFailure, "refusing to download "+raw+": weg downloads tools only over https", nil)
	}
	return nil
}

// httpsRedirects refuses a redirect to anything but https, and stops after
// ten as the default policy does.
func httpsRedirects(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return fmt.Errorf("refusing redirect to %s: weg downloads tools only over https", req.URL)
	}
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}

// extract returns the content of asset.Member from a tar.gz archive. The
// member must be a regular file no larger than maxDownload.
func extract(archive []byte, asset Asset) ([]byte, error) {
	fail := func(err error) error {
		return errs.Failure(errs.CodeFailure, "unpack "+asset.URL, err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fail(fmt.Errorf("gzip: %w", err))
	}
	tr := tar.NewReader(zr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fail(fmt.Errorf("the archive has no %s", asset.Member))
		}
		if err != nil {
			return nil, fail(fmt.Errorf("tar: %w", err))
		}
		if path.Clean(hdr.Name) != asset.Member {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, fail(fmt.Errorf("%s in the archive is not a regular file", asset.Member))
		}
		if hdr.Size > maxDownload {
			return nil, fail(fmt.Errorf("%s is %w (%d bytes)", asset.Member, errTooLarge, maxDownload))
		}
		data, err := readCapped(tr)
		if err != nil {
			return nil, fail(err)
		}
		return data, nil
	}
}
