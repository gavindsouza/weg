package creds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
)

const leakSecret = "S3CR3T-6f1d"

// leakCheck collects every string a caller could show: errors with their
// JSON payload and hint, values in each fmt verb and as JSON, and notices.
type leakCheck struct {
	t    *testing.T
	seen int
}

func (c *leakCheck) text(where, s string) {
	c.t.Helper()
	c.seen++
	if strings.Contains(s, leakSecret) {
		c.t.Errorf("%s shows the secret: %s", where, s)
	}
}

func (c *leakCheck) value(where string, v any) {
	c.t.Helper()
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		c.text(where+" "+verb, fmt.Sprintf(verb, v))
	}
	b, err := json.Marshal(v)
	if err != nil {
		c.t.Fatalf("%s: marshal: %v", where, err)
	}
	c.text(where+" json", string(b))
}

func (c *leakCheck) err(where string, err error) {
	c.t.Helper()
	if err == nil {
		c.t.Errorf("%s: no error", where)
		return
	}
	c.value(where, err)
	c.text(where+" Error", err.Error())
	c.value(where+" payload", errs.ToPayload(err))
	var e *errs.Error
	if errors.As(err, &e) {
		c.text(where+" hint", e.Hint)
	}
}

// TestSecretsNeverLeak sends one secret through every path that can fail
// or report, and checks no string a caller could show contains it.
func TestSecretsNeverLeak(t *testing.T) {
	c := &leakCheck{t: t}
	ctx := context.Background()
	keyringRecord := "[site.\"" + hostA + "\"]\nstore = \"keyring\"\n"

	headless, path := newManager(t, headlessEnv, trapKeyring{t})
	writeCreds(t, path, keyringRecord)
	_, err := headless.Lookup(ctx, Request{Host: hostA, Secret: leakSecret})
	c.err("headless Lookup", err)
	_, err = headless.Delete(ctx, hostA)
	c.err("headless Delete", err)
	s, err := headless.Save(ctx, hostA, "k", leakSecret)
	if err != nil {
		t.Fatal(err)
	}
	c.value("Saved", s)
	cred, err := headless.Lookup(ctx, Request{Host: hostA})
	if err != nil || cred.Secret.Reveal() != leakSecret {
		t.Fatalf("Lookup = %v, want the saved secret", err)
	}
	c.value("Credential", cred)
	c.value("Location", headless.Where(hostA, ""))
	r, err := headless.Delete(ctx, hostA)
	if err != nil {
		t.Fatal(err)
	}
	c.value("Removed", r)
	_, err = headless.Lookup(ctx, Request{Host: hostA, Secret: leakSecret})
	c.err("no credentials", err)
	_, err = headless.Save(ctx, hostA, "", leakSecret)
	c.err("Save without a key", err)

	forced, path := newManager(t, with(headlessEnv, EnvStore, "keyring"), brokenKeyring{})
	writeCreds(t, path, keyringRecord)
	_, err = forced.Save(ctx, hostB, "k", leakSecret)
	c.err("forced Save", err)
	_, err = forced.Lookup(ctx, Request{Host: hostA})
	c.err("forced Lookup", err)
	_, err = forced.Delete(ctx, hostA)
	c.err("forced Delete", err)

	slow, _ := newManager(t, with(headlessEnv, EnvStore, "keyring"), newFake(t, hostA), func(o *Options) {
		o.CallTimeout = 20 * time.Millisecond
	})
	_, err = slow.Save(ctx, hostA, "k", leakSecret)
	c.err("timeout", err)

	checkMalformed(t, c)
	checkDesktop(t, c)
	if c.seen < 100 {
		t.Errorf("checked %d strings, want every path covered", c.seen)
	}
}

// checkMalformed puts the secret on the bad line of a credentials file and
// of an export's file.
func checkMalformed(t *testing.T, c *leakCheck) {
	t.Helper()
	ctx := context.Background()
	for _, bad := range []string{
		"api_secret = " + leakSecret + "\n",
		"api_secret = \"" + leakSecret + "\n",
	} {
		m, path := newManager(t, headlessEnv, trapKeyring{t})
		writeCreds(t, path, "[site.\""+hostA+"\"]\napi_key = \"k\"\n"+bad)
		_, err := m.Lookup(ctx, Request{Host: hostA})
		c.err("malformed Lookup", err)
		_, err = m.Save(ctx, hostA, "k", leakSecret)
		c.err("malformed Save", err)
		_, err = m.Delete(ctx, hostA)
		c.err("malformed Delete", err)
		c.value("malformed Where", m.Where(hostA, ""))

		export := t.TempDir()
		writeCreds(t, filepath.Join(export, ".weg", fileName), "[auth]\napi_key = \"k\"\n"+bad)
		_, err = m.Lookup(ctx, Request{Host: hostA, ExportDir: export})
		c.err("malformed export Lookup", err)
		c.value("malformed export Where", m.Where(hostA, export))
	}
}

// checkDesktop runs the keyring path and the probe fallback, notices
// included.
func checkDesktop(t *testing.T, c *leakCheck) {
	t.Helper()
	ctx := context.Background()
	m, _ := newManager(t, desktop, SystemKeyring())
	s, err := m.Save(ctx, hostA, "k", leakSecret)
	if err != nil || s.Store != KindKeyring {
		t.Fatalf("Save = %+v, %v", s, err)
	}
	c.value("keyring Saved", s)
	cred, err := m.Lookup(ctx, Request{Host: hostA})
	if err != nil || cred.Source != SourceKeyring {
		t.Fatalf("Lookup = %+v, %v", cred, err)
	}
	c.value("keyring Credential", cred)
	c.value("keyring Location", m.Where(hostA, ""))
	r, err := m.Delete(ctx, hostA)
	if err != nil {
		t.Fatal(err)
	}
	c.value("keyring Removed", r)

	var notices []string
	locked, _ := newManager(t, desktop, newFake(t, probeAccount), func(o *Options) {
		o.ProbeTimeout = 20 * time.Millisecond
		o.Notice = func(s string) { notices = append(notices, s) }
	})
	s, err = locked.Save(ctx, hostA, "k", leakSecret)
	if err != nil || len(notices) != 1 {
		t.Fatalf("Save = %+v, %v, notices %q; want one fallback", s, err, notices)
	}
	c.value("fallback Saved", s)
	for _, n := range notices {
		c.text("notice", n)
	}
}
