package creds

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/credtoml"
)

// The environment variables that carry a credential. Each one overrides
// both stores for its half.
const (
	EnvKeyVar    = "WEG_API_KEY"
	EnvSecretVar = "WEG_API_SECRET"
)

// SourceNone is the Location of a host with no credential anywhere.
const SourceNone Source = "none"

// fileName is the credentials file inside the config directory.
const fileName = "credentials.toml"

// Options configure a Manager. Zero fields take the process defaults:
// os.Getenv, runtime.GOOS, the keyring set by UseKeyring, and the
// KeyringStore defaults.
type Options struct {
	Getenv func(string) string
	GOOS   string
	// ConfigDir holds credentials.toml. Empty means it could not be found,
	// and every call that needs the file fails.
	ConfigDir    string
	Keyring      Keyring
	Service      string
	ProbeTimeout time.Duration
	CallTimeout  time.Duration
	// Notice receives the one line a fallback to the file prints.
	Notice func(string)
}

// Manager resolves, saves and removes site credentials across the flags,
// the environment, an export's own file, the credentials file and the
// keyring. It calls the keyring only when Detect allows it, so a headless
// run never reaches the keyring, even for a host recorded there.
type Manager struct {
	getenv     func(string) string
	goos       string
	dir        string
	ring       *KeyringStore
	notice     func(string)
	noticeOnce sync.Once
}

// New returns a Manager configured by o.
func New(o Options) *Manager {
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.GOOS == "" {
		o.GOOS = runtime.GOOS
	}
	if o.Keyring == nil {
		o.Keyring = currentKeyring()
	}
	if o.Notice == nil {
		o.Notice = func(string) {}
	}
	return &Manager{
		getenv: o.Getenv,
		goos:   o.GOOS,
		dir:    o.ConfigDir,
		ring: NewKeyringStore(o.Keyring, KeyringOptions{
			Service: o.Service, ProbeTimeout: o.ProbeTimeout, CallTimeout: o.CallTimeout,
		}),
		notice: o.Notice,
	}
}

// Default returns the Manager for this process: its environment, the
// credentials file in $XDG_CONFIG_HOME/weg or $HOME/.config/weg, and the
// keyring set by UseKeyring. notice receives the fallback line; nil drops
// it.
func Default(notice func(string)) *Manager {
	return ForEnv(os.Getenv, notice)
}

// ForEnv is Default with the environment read through getenv: the
// credential variables, the store choice and the config directory all come
// from it, so a command can run against an environment it was handed.
func ForEnv(getenv func(string) string, notice func(string)) *Manager {
	return New(Options{
		Getenv:       getenv,
		GOOS:         runtime.GOOS,
		ConfigDir:    configDir(getenv),
		Keyring:      currentKeyring(),
		Service:      DefaultService,
		ProbeTimeout: DefaultProbeTimeout,
		CallTimeout:  DefaultCallTimeout,
		Notice:       notice,
	})
}

// configDir is $XDG_CONFIG_HOME/weg, else $HOME/.config/weg, else the
// user's home directory as the system reports it.
func configDir(getenv func(string) string) string {
	if x := getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "weg")
	}
	home := getenv("HOME")
	if home == "" {
		var err error
		if home, err = os.UserHomeDir(); err != nil {
			return ""
		}
	}
	return filepath.Join(home, ".config", "weg")
}

// Request names the site whose credential Lookup resolves, and the flag
// values, empty when not given.
type Request struct {
	Host      string
	ExportDir string
	Key       string
	Secret    Secret
}

// Lookup resolves the credential for r. Each half comes from its flag, else
// its environment variable; when both are set they win. Then the export's
// .weg/credentials.toml, then the credentials file record for r.Host. A
// record kept in the keyring is read only when Detect, and for an unforced
// keyring the probe, allow it; otherwise Lookup refuses with
// keyring_unavailable and names the overrides.
func (m *Manager) Lookup(ctx context.Context, r Request) (Credential, error) {
	if c, ok := m.flagsOrEnv(r); ok {
		return c, nil
	}
	if r.ExportDir != "" {
		e, ok, err := credtoml.ReadExport(r.ExportDir)
		if err != nil {
			return Credential{}, err
		}
		if ok && complete(e) {
			return Credential{Key: e.APIKey, Secret: Secret(e.APISecret), Source: SourceExport}, nil
		}
	}
	_, f, err := m.read()
	if err != nil {
		return Credential{}, err
	}
	e, ok := f.Sites[r.Host]
	switch {
	case r.Host == "" || !ok:
		return Credential{}, noCredentials(r.Host)
	case e.Store == credtoml.StoreKeyring:
		return m.lookupKeyring(ctx, r.Host, f.Store)
	case !complete(e):
		return Credential{}, noCredentials(r.Host)
	}
	return Credential{Key: e.APIKey, Secret: Secret(e.APISecret), Source: SourceFile}, nil
}

// flagsOrEnv merges each half from its flag, else its environment variable.
// The source is env only when both halves came from the environment.
func (m *Manager) flagsOrEnv(r Request) (Credential, bool) {
	c := Credential{Key: r.Key, Secret: r.Secret, Source: SourceFlags}
	fromEnv := 0
	if c.Key == "" {
		c.Key = m.getenv(EnvKeyVar)
		fromEnv++
	}
	if c.Secret == "" {
		c.Secret = Secret(m.getenv(EnvSecretVar))
		fromEnv++
	}
	if c.Key == "" || c.Secret == "" {
		return Credential{}, false
	}
	if fromEnv == 2 {
		c.Source = SourceEnv
	}
	return c, true
}

func (m *Manager) lookupKeyring(ctx context.Context, host, configured string) (Credential, error) {
	d, _, err := m.decide(ctx, configured)
	if err != nil {
		return Credential{}, err
	}
	if d.Store != KindKeyring {
		return Credential{}, keyringRefused(host, d.Reason)
	}
	c, err := m.ring.Get(ctx, host)
	switch {
	case errors.Is(err, ErrNotFound):
		return Credential{}, noCredentials(host)
	case err != nil:
		return Credential{}, keyringFailure(d, err)
	}
	return c, nil
}

// Saved reports where Save put a credential.
type Saved struct {
	Host  string `json:"host"`
	Store Kind   `json:"store"`
	// Path is the credentials file, which records the store either way.
	Path string `json:"path"`
	// Fallback is why the keyring was not used, when its probe failed.
	Fallback string `json:"fallback,omitempty"`
	// LeftInKeyring is true when the host was kept in the keyring before,
	// and this save went to the file without calling the keyring.
	LeftInKeyring bool `json:"left_in_keyring,omitempty"`
}

// Save stores host's key and secret in the store Detect picks. An unforced
// keyring that fails its probe sends the save to the file, with one notice
// per Manager. A save to the keyring rewrites the host's file record to
// hold no key or secret, which migrates an older entry; username and
// password stay.
func (m *Manager) Save(ctx context.Context, host, key string, secret Secret) (Saved, error) {
	if host == "" || key == "" || secret == "" {
		return Saved{}, errs.Usage(errs.CodeUsage, "saving credentials needs a site host, an API key and an API secret")
	}
	path, f, err := m.read()
	if err != nil {
		return Saved{}, err
	}
	d, fellBack, err := m.decide(ctx, f.Store)
	if err != nil {
		return Saved{}, err
	}
	s := Saved{Host: host, Store: d.Store, Path: path}
	if fellBack {
		s.Fallback = d.Reason
		m.noticeOnce.Do(func() { m.notice(d.Reason + "; using the file for now") })
	}
	if d.Store == KindKeyring {
		err = m.saveKeyring(ctx, d, path, host, Credential{Key: key, Secret: secret})
	} else {
		err = credtoml.UpdateSite(path, host, func(old credtoml.Entry, _ bool) (credtoml.Entry, bool, error) {
			s.LeftInKeyring = old.Store == credtoml.StoreKeyring
			old.APIKey, old.APISecret, old.Store = key, secret.Reveal(), credtoml.StoreFile
			return old, true, nil
		})
	}
	if err != nil {
		return Saved{}, err
	}
	return s, nil
}

// saveKeyring sets the keyring item, then records the host as kept there,
// dropping any key and secret the file held.
func (m *Manager) saveKeyring(ctx context.Context, d Decision, path, host string, c Credential) error {
	if err := m.ring.Set(ctx, host, c); err != nil {
		return keyringFailure(d, err)
	}
	return credtoml.UpdateSite(path, host, func(old credtoml.Entry, _ bool) (credtoml.Entry, bool, error) {
		old.APIKey, old.APISecret, old.Store = "", "", credtoml.StoreKeyring
		return old, true, nil
	})
}

// Removed reports what Delete removed.
type Removed struct {
	Host string `json:"host"`
	// Keyring is true when an item was removed from the keyring.
	Keyring bool `json:"keyring"`
	// File is true when a record was removed from the credentials file.
	File bool   `json:"file"`
	Path string `json:"path"`
}

// Delete removes host's credential. Under a keyring decision it removes
// the keyring item and the file record. Under a file decision it removes
// only the file record, and refuses with keyring_unavailable, keeping the
// record, when the record says the secret is in the keyring.
func (m *Manager) Delete(ctx context.Context, host string) (Removed, error) {
	if host == "" {
		return Removed{}, errs.Usage(errs.CodeUsage, "removing credentials needs a site host")
	}
	path, f, err := m.read()
	if err != nil {
		return Removed{}, err
	}
	d, _, err := m.decide(ctx, f.Store)
	if err != nil {
		return Removed{}, err
	}
	r := Removed{Host: host, Path: path}
	if d.Store == KindKeyring {
		switch derr := m.ring.Delete(ctx, host); {
		case derr == nil:
			r.Keyring = true
		case !errors.Is(derr, ErrNotFound):
			return Removed{}, keyringFailure(d, derr)
		}
	} else if e, ok := f.Sites[host]; ok && e.Store == credtoml.StoreKeyring {
		return Removed{}, keyringRefused(host, d.Reason)
	}
	err = credtoml.UpdateSite(path, host, func(_ credtoml.Entry, found bool) (credtoml.Entry, bool, error) {
		r.File = found
		return credtoml.Entry{}, false, nil
	})
	if err != nil {
		return Removed{}, err
	}
	return r, nil
}

// Location says where a host's credential would come from, without reading
// the keyring.
type Location struct {
	Host   string `json:"host"`
	Source Source `json:"source"`
	// Path is the file that holds the credential, or records that the
	// keyring holds it.
	Path string `json:"path,omitempty"`
	// Problem is why a file could not be read.
	Problem string `json:"problem,omitempty"`
}

// Where reports where host's credential is: the environment, the export's
// file, the store recorded in the credentials file, or none. It never calls
// the keyring.
func (m *Manager) Where(host, exportDir string) Location {
	if m.getenv(EnvKeyVar) != "" && m.getenv(EnvSecretVar) != "" {
		return Location{Host: host, Source: SourceEnv}
	}
	none := func(err error) Location { return Location{Host: host, Source: SourceNone, Problem: err.Error()} }
	if exportDir != "" {
		e, ok, err := credtoml.ReadExport(exportDir)
		if err != nil {
			return none(err)
		}
		if ok && complete(e) {
			return Location{Host: host, Source: SourceExport, Path: filepath.Join(exportDir, ".weg", fileName)}
		}
	}
	path, f, err := m.read()
	if err != nil {
		return none(err)
	}
	e, ok := f.Sites[host]
	switch {
	case !ok || host == "":
		return Location{Host: host, Source: SourceNone}
	case e.Store == credtoml.StoreKeyring:
		return Location{Host: host, Source: SourceKeyring, Path: path}
	case complete(e):
		return Location{Host: host, Source: SourceFile, Path: path}
	}
	return Location{Host: host, Source: SourceNone}
}

// SaveExport writes key and secret to the export's .weg/credentials.toml,
// keeping its other tables.
func (*Manager) SaveExport(dir, key string, secret Secret) error {
	return credtoml.WriteExport(dir, credtoml.Entry{APIKey: key, APISecret: secret.Reveal()})
}

// decide runs Detect and, for an unforced keyring, the probe. A failed
// probe turns the decision into the file, with the probe's reason, and
// reports the fallback.
func (m *Manager) decide(ctx context.Context, configured string) (Decision, bool, error) {
	d, err := Detect(m.getenv, m.goos, configured)
	if err != nil || d.Store != KindKeyring || d.Forced {
		return d, false, err
	}
	if perr := m.ring.Probe(ctx); perr != nil {
		if ctx.Err() != nil {
			return Decision{}, false, perr
		}
		return Decision{Store: KindFile, Reason: perr.Error()}, true, nil
	}
	return d, false, nil
}

func (m *Manager) read() (string, credtoml.File, error) {
	if m.dir == "" {
		return "", credtoml.File{}, errs.Failure(errs.CodeConfig,
			"cannot find the credentials file: neither XDG_CONFIG_HOME nor HOME is set", nil)
	}
	path := filepath.Join(m.dir, fileName)
	f, err := credtoml.Read(path)
	return path, f, err
}

func complete(e credtoml.Entry) bool { return e.APIKey != "" && e.APISecret != "" }

func noCredentials(host string) error {
	what := host
	if what == "" {
		what = "this site"
	}
	return errs.Usage(errs.CodeNoCredentials, fmt.Sprintf(
		"no credentials for %s; run weg remote login <url>, set %s and %s, or pass --api-key and --api-secret",
		what, EnvKeyVar, EnvSecretVar))
}

// keyringRefused is the refusal for a host kept in the keyring when this
// session does not use it. The remedy is in the message because legacy
// commands print only the message.
func keyringRefused(host, reason string) error {
	return errs.Refused(errs.CodeKeyringUnavailable, fmt.Sprintf(
		"credentials for %s are kept in the system keyring, which weg does not use in this session (%s); "+
			"set %s and %s, or %s=keyring", host, reason, EnvKeyVar, EnvSecretVar, EnvStore))
}

// keyringFailure turns an unusable keyring, after the decision picked it,
// into a failure: a chosen keyring that fails is an error, never a
// fallback. Other errors pass through.
func keyringFailure(d Decision, err error) error {
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeKeyringUnavailable {
		return err
	}
	return errs.Failure(errs.CodeKeyringFailed,
		fmt.Sprintf("the system keyring was chosen (%s) and cannot be used: %s", d.Reason, e.Message), e.Err)
}
