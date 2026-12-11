package self

import (
	"errors"
	"io/fs"
	"net/http"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/cli/cmdutil"
	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/iostreams"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/toolchain"
)

// refuseHTTP fails every request without touching the network and records
// the URLs asked for.
type refuseHTTP struct{ urls *[]string }

func (r refuseHTTP) RoundTrip(req *http.Request) (*http.Response, error) {
	*r.urls = append(*r.urls, req.URL.String())
	return nil, errors.New("no network in tests")
}

func fakeEnv(urls *[]string, found map[string]string) toolchain.Env {
	return toolchain.Env{
		Getenv: func(k string) string {
			if k == "HOME" {
				return "/nonexistent-home"
			}
			return ""
		},
		LookPath: func(name string) (string, error) {
			if p, ok := found[name]; ok {
				return p, nil
			}
			return "", errors.New("not found")
		},
		Stat:   func(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist },
		HTTP:   &http.Client{Transport: refuseHTTP{urls}},
		GOOS:   "linux",
		GOARCH: "amd64",
	}
}

func execInstall(t *testing.T, env toolchain.Env) (string, string, error) {
	t.Helper()
	ios, _, out, errOut := iostreams.Test()
	f := &cmdutil.Factory{IOStreams: ios, Runner: &run.Fake{}, Getenv: env.Getenv}
	cmd := NewCmdInstallTools(f, func(o *InstallToolsOptions) error {
		o.Env = env
		return installTools(t.Context(), o)
	})
	cmd.SetArgs(nil)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	err := cmd.Execute()
	return out.String(), errOut.String(), err
}

func TestAllToolsPresentIsReportedOnStderr(t *testing.T) {
	var urls []string
	env := fakeEnv(&urls, map[string]string{"nix": "/bin/nix", "devbox": "/bin/devbox", "uv": "/bin/uv"})
	out, errOut, err := execInstall(t, env)
	if err != nil {
		t.Fatal(err)
	}
	if out != "" || len(urls) != 0 {
		t.Fatalf("stdout %q, requests %v", out, urls)
	}
	for _, want := range []string{"nix is installed", "devbox is installed", "uv is installed"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q: %q", want, errOut)
		}
	}
}

func TestMissingNixIsOnlyReported(t *testing.T) {
	var urls []string
	env := fakeEnv(&urls, map[string]string{"devbox": "/bin/devbox", "uv": "/bin/uv"})
	out, errOut, err := execInstall(t, env)
	if err != nil {
		t.Fatal(err)
	}
	if out != "" || !strings.Contains(errOut, "nix is not installed.") {
		t.Fatalf("stdout %q stderr %q", out, errOut)
	}
}

func TestInstallFailureIsAnError(t *testing.T) {
	// A missing devbox is downloaded; the env has no network, so the
	// install fails and the command exits non-zero.
	var urls []string
	env := fakeEnv(&urls, map[string]string{"nix": "/bin/nix", "uv": "/bin/uv"})
	_, _, err := execInstall(t, env)
	if err == nil || errs.ExitCode(err) == 0 {
		t.Fatalf("want a failure, got %v", err)
	}
	if len(urls) != 1 || !strings.Contains(urls[0], "devbox") {
		t.Fatalf("requests: %v", urls)
	}
}

func TestArgumentsAreAUsageError(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	f := &cmdutil.Factory{IOStreams: ios, Getenv: func(string) string { return "" }}
	cmd := NewCmdSelf(f)
	cmd.SetArgs([]string{"install-tools", "x"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if got := errs.ExitCode(cmd.Execute()); got != errs.ExitUsage {
		t.Fatalf("exit %d", got)
	}
}
