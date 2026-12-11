package pull

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

// wantCode fails t unless err is an *errs.Error with code and exit status.
func wantCode(t *testing.T, err error, code string, exit int) {
	t.Helper()
	e, ok := errors.AsType[*errs.Error](err)
	if !ok {
		t.Fatalf("err = %v (%T), want an *errs.Error", err, err)
	}
	if e.Code != code || errs.ExitCode(err) != exit {
		t.Errorf("code/exit = %s/%d, want %s/%d (%v)", e.Code, errs.ExitCode(err), code, exit, err)
	}
}

// A pull outside an export is a usage error with a stable code.
func TestPullOutsideAnExportExitsNoProject(t *testing.T) {
	t.Chdir(t.TempDir())
	_, err := Pull(t.Context(), PullOptions{})
	wantCode(t, err, errs.CodeNoProject, errs.ExitUsage)
}

// A clone into a directory that already exists, and holds no partial clone
// to resume, is refused before anything is fetched or written.
func TestCloneRefusesAnExistingExport(t *testing.T) {
	dir := t.TempDir()
	err := Clone(t.Context(), []string{"http://localhost:1/", dir}, CloneOptions{NonInteractive: true})
	wantCode(t, err, errs.CodeExportExists, errs.ExitUsage)
}

// scenarioWithClone clones a site with one Server Script and returns the
// scenario, ready to pull.
func scenarioWithClone(t *testing.T) *scenario {
	t.Helper()
	sc := newScenario(t)
	sc.site.docs["Server Script/Calc"] = calcScript("x = 1")
	if err := sc.clone(CloneOptions{}); err != nil {
		t.Fatalf("clone: %v", err)
	}
	return sc
}

// A site that refuses the API key is site_auth, not a generic failure.
func TestPullSiteRefusingTheKeyIsSiteAuth(t *testing.T) {
	sc := scenarioWithClone(t)
	sc.site.status["/api/method/frappe.ping"] = http.StatusUnauthorized
	_, err := sc.pull(PullOptions{})
	wantCode(t, err, errs.CodeSiteAuth, errs.ExitFailure)
}

// A site that cannot be reached is site_unreachable and worth retrying.
func TestPullSiteDownIsSiteUnreachable(t *testing.T) {
	sc := scenarioWithClone(t)
	sc.site.srv.Close()
	_, err := sc.pull(PullOptions{})
	wantCode(t, err, errs.CodeSiteUnreachable, errs.ExitFailure)
	if e, _ := errors.AsType[*errs.Error](err); !e.Retryable {
		t.Errorf("site_unreachable is not retryable: %v", err)
	}
}

// An error status on a list is site_error, with the status in the message.
func TestPullSiteErrorOnAListIsSiteError(t *testing.T) {
	sc := scenarioWithClone(t)
	sc.site.status["/api/resource/Server Script"] = http.StatusInternalServerError
	_, err := sc.pull(PullOptions{})
	wantCode(t, err, errs.CodeSiteError, errs.ExitFailure)
	if !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("the message does not name the status: %v", err)
	}
}

// A clone against a site that refuses the key carries the same codes.
func TestCloneSiteRefusingTheKeyIsSiteAuth(t *testing.T) {
	sc := newScenario(t)
	sc.site.status["/api/method/frappe.ping"] = http.StatusForbidden
	wantCode(t, sc.clone(CloneOptions{}), errs.CodeSiteAuth, errs.ExitFailure)
}
