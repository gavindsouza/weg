package creds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gavindsouza/weg/internal/errs"
)

// Time limits on keyring calls. The library sets none, and a Secret Service
// that accepts a call and never answers blocks it for good.
const (
	// DefaultProbeTimeout bounds the first keyring access in a process.
	DefaultProbeTimeout = 3 * time.Second
	// DefaultCallTimeout bounds every later Get, Set and Delete.
	DefaultCallTimeout = 15 * time.Second
)

// DefaultService is the keyring service weg's items live under.
const DefaultService = "weg"

// probeAccount is an account that normally holds no item: reading it shows
// whether the keyring answers, and unlocks it, without reading a secret.
const probeAccount = "weg-probe"

// KeyringOptions tune a KeyringStore. Zero fields take the defaults.
type KeyringOptions struct {
	Service      string
	ProbeTimeout time.Duration
	CallTimeout  time.Duration
}

// KeyringStore keeps credentials in a keyring under one service, with the
// host as the account and the key and secret as one JSON item.
//
// The first call in a process probes the keyring; an unusable keyring makes
// that call and every later one fail with keyring_unavailable. A call that
// does not answer in time fails with keyring_timeout and is never retried
// against the file.
type KeyringStore struct {
	ring  Keyring
	opts  KeyringOptions
	once  sync.Once
	probe error
}

// NewKeyringStore returns the store over ring.
func NewKeyringStore(ring Keyring, opts KeyringOptions) *KeyringStore {
	if opts.Service == "" {
		opts.Service = DefaultService
	}
	if opts.ProbeTimeout <= 0 {
		opts.ProbeTimeout = DefaultProbeTimeout
	}
	if opts.CallTimeout <= 0 {
		opts.CallTimeout = DefaultCallTimeout
	}
	return &KeyringStore{ring: ring, opts: opts}
}

// Kind returns KindKeyring.
func (*KeyringStore) Kind() Kind { return KindKeyring }

// item is the keyring value: the key and secret together. Set builds it as
// a map with the same two keys, since the whole value is the secret.
type item struct {
	APIKey    string `json:"api_key"`
	APISecret string `json:"api_secret"`
}

// Get returns host's key and secret.
func (s *KeyringStore) Get(ctx context.Context, host string) (Credential, error) {
	v, err := s.call(ctx, "read", host, func() (string, error) { return s.ring.Get(s.opts.Service, host) })
	if err != nil {
		return Credential{}, err
	}
	var it item
	if json.Unmarshal([]byte(v), &it) != nil {
		// The decoder's text can quote the item, so it stays out.
		return Credential{}, errs.Failure(errs.CodeKeyringFailed,
			"the keyring item for "+host+" is not a weg credential", nil)
	}
	return Credential{Key: it.APIKey, Secret: Secret(it.APISecret), Source: SourceKeyring}, nil
}

// Set stores c's key and secret for host.
func (s *KeyringStore) Set(ctx context.Context, host string, c Credential) error {
	v, err := json.Marshal(map[string]string{"api_key": c.Key, "api_secret": c.Secret.Reveal()})
	if err != nil {
		return errs.Failure(errs.CodeKeyringFailed, "could not encode the keyring item for "+host, nil)
	}
	_, err = s.call(ctx, "write", host, func() (string, error) {
		return "", s.ring.Set(s.opts.Service, host, string(v))
	})
	return err
}

// Delete removes host's item.
func (s *KeyringStore) Delete(ctx context.Context, host string) error {
	_, err := s.call(ctx, "delete", host, func() (string, error) {
		return "", s.ring.Delete(s.opts.Service, host)
	})
	return err
}

// Probe reports whether the keyring is usable, checking once per store: a
// read of an account that normally does not exist, within the probe limit.
// Not found, or a value, means usable. Anything else is a
// keyring_unavailable refusal with the reason. The context of the first
// call decides the cached result.
func (s *KeyringStore) Probe(ctx context.Context) error {
	s.once.Do(func() { s.probe = s.runProbe(ctx) })
	return s.probe
}

func (s *KeyringStore) runProbe(ctx context.Context) error {
	_, err := within(ctx, s.opts.ProbeTimeout, func() (string, error) {
		return s.ring.Get(s.opts.Service, probeAccount)
	})
	switch {
	case err == nil, errors.Is(err, ErrNotFound):
		return nil
	case ctx.Err() != nil:
		return err
	case errors.Is(err, errTimedOut):
		return unavailable(fmt.Sprintf("keyring is locked or did not answer in %s", s.opts.ProbeTimeout), nil)
	default:
		return unavailable("keyring is unusable", err)
	}
}

// call probes the keyring, then runs fn within the call limit and maps its
// error for host.
func (s *KeyringStore) call(ctx context.Context, op, host string, fn func() (string, error)) (string, error) {
	if err := s.Probe(ctx); err != nil {
		return "", err
	}
	v, err := within(ctx, s.opts.CallTimeout, fn)
	switch {
	case err == nil:
		return v, nil
	case errors.Is(err, ErrNotFound):
		return "", notFound(KindKeyring, host)
	case errors.Is(err, errTimedOut):
		e := errs.Failure(errs.CodeKeyringTimeout,
			fmt.Sprintf("the system keyring did not answer in %s", s.opts.CallTimeout), nil)
		e.Retryable = true
		return "", e
	case ctx.Err() != nil:
		return "", err
	default:
		return "", errs.Failure(errs.CodeKeyringFailed, "could not "+op+" the keyring item for "+host, err)
	}
}

func unavailable(msg string, cause error) error {
	e := errs.Refused(errs.CodeKeyringUnavailable, msg).
		WithHint("set " + EnvStore + "=file to keep credentials in the credentials file")
	e.Err = cause
	return e
}

// errTimedOut marks a keyring call that did not answer within its limit.
var errTimedOut = errors.New("timed out")

// within runs fn in a goroutine and waits for it at most limit, or until ctx
// ends. A call that does not answer is abandoned: the library cannot cancel
// it, and the process exits soon after.
func within(ctx context.Context, limit time.Duration, fn func() (string, error)) (string, error) {
	type result struct {
		v   string
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := fn()
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		return r.v, r.err
	case <-time.After(limit):
		return "", errTimedOut
	case <-ctx.Done():
		return "", fmt.Errorf("keyring call: %w", ctx.Err())
	}
}
