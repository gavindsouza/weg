package creds

import (
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
)

// ErrNotFound reports that the keyring or the file holds no item for the
// requested account or host.
var ErrNotFound = errors.New("not found")

// Keyring is the slice of a system keyring weg uses: one secret per service
// and account.
type Keyring interface {
	Get(service, user string) (string, error)
	Set(service, user, secret string) error
	Delete(service, user string) error
}

// SystemKeyring returns the operating system's keyring: the Secret Service
// on Linux, the Keychain on macOS. Calls through it have no time limit of
// their own; KeyringStore adds them.
func SystemKeyring() Keyring { return systemKeyring{} }

type systemKeyring struct{}

func (systemKeyring) Get(service, user string) (string, error) {
	v, err := keyring.Get(service, user)
	if err != nil {
		return "", keyringError("read", err)
	}
	return v, nil
}

func (systemKeyring) Set(service, user, secret string) error {
	if err := keyring.Set(service, user, secret); err != nil {
		return keyringError("write", err)
	}
	return nil
}

func (systemKeyring) Delete(service, user string) error {
	if err := keyring.Delete(service, user); err != nil {
		return keyringError("delete", err)
	}
	return nil
}

// keyringError maps the library's not-found error to ErrNotFound and wraps
// every other error with the operation.
func keyringError(op string, err error) error {
	if errors.Is(err, keyring.ErrNotFound) {
		return ErrNotFound
	}
	return fmt.Errorf("system keyring %s: %w", op, err)
}
