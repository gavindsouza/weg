package site

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"

	"github.com/gavindsouza/weg/internal/errs"
)

// Classify gives a failed site request a stable error code. op names what
// was being done ("connect", "fetch"). A nil error stays nil and a
// cancelled context is returned as it is, so it still exits as an
// interrupt. A refused API key is site_auth, any other error status is
// site_error and a request that got no answer is site_unreachable, which
// is worth retrying; anything else keeps its text under op.
func Classify(op string, err error) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	if apiErr, ok := errors.AsType[*APIError](err); ok {
		if apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden {
			return errs.Failure(errs.CodeSiteAuth,
				fmt.Sprintf("%s: the site refused the API key (HTTP %d)", op, apiErr.StatusCode), err)
		}
		return errs.Failure(errs.CodeSiteError,
			fmt.Sprintf("%s: the site answered HTTP %d", op, apiErr.StatusCode), err)
	}
	if _, isNet := errors.AsType[net.Error](err); isNet {
		return unreachable(op, err)
	}
	if _, isURL := errors.AsType[*url.Error](err); isURL {
		return unreachable(op, err)
	}
	return fmt.Errorf("%s: %w", op, err)
}

func unreachable(op string, err error) error {
	e := errs.Failure(errs.CodeSiteUnreachable, op+": cannot reach the site", err)
	e.Retryable = true
	return e
}
