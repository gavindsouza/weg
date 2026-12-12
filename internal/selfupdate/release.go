package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
)

// Size caps on what an update reads. Tests lower them.
var (
	maxReleaseJSON int64 = 1 << 20
	maxChecksums   int64 = 64 << 10
	maxBundle      int64 = 4 << 20
	maxArchive     int64 = 128 << 20
)

// release is the latest release as the GitHub API describes it.
type release struct {
	// Tag is the git tag, such as v0.1.0; Version is it without the v.
	Tag     string
	Version string
	// Assets maps each asset's file name to its https download URL.
	Assets map[string]string
}

type apiRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// latestRelease reads the latest release of env.Repo from the GitHub API,
// without credentials.
func latestRelease(ctx context.Context, env Env, current string) (release, error) {
	endpoint := strings.TrimSuffix(env.APIBase, "/") + "/repos/" + env.Repo + "/releases/latest"
	body, err := get(ctx, env.HTTP, request{
		url:    endpoint,
		accept: "application/vnd.github+json",
		agent:  "weg/" + current,
		limit:  maxReleaseJSON,
	})
	if err != nil {
		return release{}, err
	}
	var api apiRelease
	if err := json.Unmarshal(body, &api); err != nil {
		return release{}, errs.Failure(errs.CodeFailure, "read the latest release from "+endpoint, err)
	}
	if api.TagName == "" {
		return release{}, errs.Failure(errs.CodeFailure, "the latest release from "+endpoint+" has no tag", nil)
	}
	rel := release{
		Tag:     api.TagName,
		Version: strings.TrimPrefix(api.TagName, "v"),
		Assets:  make(map[string]string, len(api.Assets)),
	}
	for _, a := range api.Assets {
		if err := requireHTTPS(a.URL); err != nil {
			return release{}, err
		}
		rel.Assets[a.Name] = a.URL
	}
	return rel, nil
}

// request is one GET an update makes.
type request struct {
	url    string
	accept string
	agent  string
	// limit caps the body; a longer one fails.
	limit int64
	// sum, when set, receives every byte of the body as it arrives.
	sum hash.Hash
}

// get fetches r.url over https and returns the body of a 200 answer. It
// never sends credentials, and it follows only https redirects.
func get(ctx context.Context, client *http.Client, r request) (body []byte, err error) {
	if err = requireHTTPS(r.url); err != nil {
		return nil, err
	}
	if client == nil {
		client = http.DefaultClient
	}
	c := *client
	c.CheckRedirect = httpsRedirects
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "build request for "+r.url, err)
	}
	if r.accept != "" {
		req.Header.Set("Accept", r.accept)
	}
	req.Header.Set("User-Agent", r.agent)
	resp, err := c.Do(req)
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "download "+r.url, err)
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil && err == nil {
			err = errs.Failure(errs.CodeFailure, "download "+r.url, cerr)
		}
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, errs.Failure(errs.CodeFailure,
			fmt.Sprintf("download %s: the server answered %s", r.url, resp.Status), nil)
	}
	var src io.Reader = resp.Body
	if r.sum != nil {
		src = io.TeeReader(resp.Body, r.sum)
	}
	body, err = readCapped(src, r.limit)
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "download "+r.url, err)
	}
	return body, nil
}

var errTooLarge = errors.New("larger than weg accepts")

// readCapped reads r to the end, failing once it passes limit bytes.
func readCapped(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w (%d bytes)", errTooLarge, limit)
	}
	return data, nil
}

func requireHTTPS(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errs.Failure(errs.CodeFailure, "parse download URL "+raw, err)
	}
	if u.Scheme != "https" || u.Host == "" {
		return errs.Failure(errs.CodeFailure,
			"refusing to download "+raw+": weg updates itself only over https", nil)
	}
	return nil
}

// httpsRedirects refuses a redirect to anything but https, and stops after
// ten as the default policy does.
func httpsRedirects(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return fmt.Errorf("refusing redirect to %s: weg updates itself only over https", req.URL)
	}
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}
