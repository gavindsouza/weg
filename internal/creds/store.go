package creds

import (
	"context"

	"github.com/gavindsouza/weg/internal/errs"
)

// Store holds one credential per site host.
type Store interface {
	// Kind names the store.
	Kind() Kind
	// Get returns the credential for host. A host with none gives an error
	// that matches ErrNotFound.
	Get(ctx context.Context, host string) (Credential, error)
	// Set stores c for host and keeps every other host's credential.
	Set(ctx context.Context, host string, c Credential) error
	// Delete removes host's credential. A host with none gives an error
	// that matches ErrNotFound.
	Delete(ctx context.Context, host string) error
}

// notFound reports that kind holds no credential for host. It matches
// ErrNotFound.
func notFound(kind Kind, host string) error {
	return errs.Failure(errs.CodeNoCredentials, "no credentials for "+host+" in the "+string(kind)+" store", ErrNotFound)
}
