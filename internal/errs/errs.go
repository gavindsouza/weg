// Package errs defines the error type, stable error codes and exit codes
// that every command shares.
//
// An *Error carries a machine-readable code, a message for people, an
// optional hint and the process exit code. ExitCode and ToPayload turn any
// error into the documented exit status and JSON error shape.
package errs

import (
	"context"
	"errors"
	"strings"
)

// Exit codes.
const (
	ExitOK          = 0
	ExitFailure     = 1
	ExitUsage       = 2
	ExitRefused     = 3
	ExitInterrupted = 130
)

// Stable error codes, safe for scripts to match on.
const (
	CodeUsage              = "usage"
	CodeFailure            = "failure"
	CodeInterrupted        = "interrupted"
	CodeNoProject          = "no_project"
	CodeNeedsPull          = "needs_pull"
	CodeNeedsConfirmation  = "needs_confirmation"
	CodeUnsupportedVersion = "unsupported_version"
	CodeGit                = "git"
	CodeUnsafeArgument     = "unsafe_argument"
	CodeExportExists       = "export_exists"
	CodeNoCredentials      = "no_credentials"
	CodeConfig             = "config"
	// CodeAmbiguousProject is a directory with markers of two layouts.
	CodeAmbiguousProject = "ambiguous_project"
	// CodeKeyringUnavailable is a refusal (exit 3): the keyring cannot be
	// used in this session, so the credential is not read or written.
	CodeKeyringUnavailable = "keyring_unavailable"
	// CodeKeyringFailed is a keyring call that failed (exit 1).
	CodeKeyringFailed = "keyring_failed"
	// CodeKeyringTimeout is a keyring call that did not answer in time
	// (exit 1, retryable).
	CodeKeyringTimeout = "keyring_timeout"
	// CodeSiteUnreachable is a request that never got an answer from the
	// site: DNS, refused connection, TLS or timeout (exit 1, retryable).
	CodeSiteUnreachable = "site_unreachable"
	// CodeSiteAuth is a site that refused the API key (exit 1).
	CodeSiteAuth = "site_auth"
	// CodeSiteError is any other error status from the site (exit 1).
	CodeSiteError = "site_error"
	// CodeUncommittedChanges is a refusal (exit 3): a pull would change
	// files with uncommitted changes.
	CodeUncommittedChanges = "uncommitted_changes"
	// CodeSiteBranchBehind is a refusal (exit 3): the team's git remote
	// holds site branch commits the export's site branch lacks.
	CodeSiteBranchBehind = "site_branch_behind"
	// CodeSiteBranchCheckedOut is a refusal (exit 3): HEAD names the site
	// branch, which a pull or push moves without touching the work tree.
	CodeSiteBranchCheckedOut = "site_branch_checked_out"
	// CodeUnknownPushBaseline is a refusal (exit 3) of the one-way
	// migration of an export made before the site branch: its push
	// baseline file is not a commit, or not an ancestor of HEAD, so the
	// site branch has no known start.
	CodeUnknownPushBaseline = "unknown_push_baseline"
	// CodeUnknownModule is a [scope] module the site has no Module Def
	// for: a usage error (exit 2) for clone --modules, a refusal (exit 3)
	// for a pull of an export whose site.toml names it.
	CodeUnknownModule = "unknown_module"
	// CodeSiteChanged is a refusal (exit 3): the site's copy of a document
	// is not the one a push or an update was based on. Its modified moved,
	// it holds a document the push would create, it deleted one the push
	// would update, or it answered a write with a TimestampMismatchError.
	CodeSiteChanged = "site_changed"
	// CodeMissingLinkTarget is a refusal (exit 3): a pushed document links
	// to a record that neither the site nor the push holds.
	CodeMissingLinkTarget = "missing_link_target"
	// CodeDoctypeMissing is a refusal (exit 3): the site has no doctype for
	// an entity type a push would write.
	CodeDoctypeMissing = "doctype_missing"
	// CodeInvalidDocument is a refusal (exit 3): a pushed file is not valid
	// JSON, or a document to create has no name.
	CodeInvalidDocument = "invalid_document"
	// CodePushIncomplete is a push that wrote some documents and failed on
	// another (exit 1); a rerun sends what is left.
	CodePushIncomplete = "push_incomplete"
	// CodeMissingModified is an update built without the modified value it
	// was based on, which weg never sends (exit 1).
	CodeMissingModified = "missing_modified"
	// CodeNoSite is a local command with no site to act on: no --site, no
	// WEG_SITE, no default site and not exactly one site (exit 2).
	CodeNoSite = "no_site"
	// CodeSiteMissing is a site that was named, by --site, WEG_SITE or the
	// default in weg.toml, but has no site_config.json (exit 2). Unlike
	// CodeNoSite it must never fall back to running without a site.
	CodeSiteMissing = "site_missing"
	// CodeHelperNoReply is a helper call that exited without a reply on
	// either channel (exit 1). weg never reruns it, because it may have
	// written to the database.
	CodeHelperNoReply = "helper_no_reply"
	// CodeNotFound is a document the site does not have: Frappe raised
	// DoesNotExistError (exit 1).
	CodeNotFound = "not_found"
	// CodePermissionDenied is an action the user may not take on the site,
	// or a method that is not whitelisted: Frappe raised PermissionError
	// (exit 1).
	CodePermissionDenied = "permission_denied"
	// CodeReadOnly is a refusal (exit 3): a query that can write was sent
	// without --write.
	CodeReadOnly = "read_only"
	// CodeFrappeError is any other exception raised on the site, by Frappe,
	// an app or the user's code (exit 1). The message names its type.
	CodeFrappeError = "frappe_error"
	// CodeExitStatus is a child process weg ran for the user, such as a
	// bench command, that exited non-zero. The exit status is the child's.
	CodeExitStatus = "exit_status"
	// CodePreflightFailed is a refusal (exit 3): a check that runs before
	// a Frappe version change found something that would stop it, and
	// nothing was changed. The message lists every failed check.
	CodePreflightFailed = "preflight_failed"
	// CodeNoBackup is a refusal (exit 3): going back to an earlier Frappe
	// version needs a backup the change took of every site, and one has
	// none. The message names the sites.
	CodeNoBackup = "no_backup"
	// CodeAwaitingRestore is a refusal (exit 3): going back left sites
	// that weg site restore --from-version-change has not restored yet,
	// so sync starts no service and migrates nothing. The message names
	// them with the command.
	CodeAwaitingRestore = "awaiting_restore"
	// CodeChangeUnfinished is a refusal (exit 3): a Frappe version change
	// stopped part way and weg.toml no longer asks for the version it was
	// heading to, so sync moves nothing. The message names the ways on.
	CodeChangeUnfinished = "version_change_unfinished"
	// CodeOldLayout is a usage error (exit 2): the project's .weg holds a
	// bench an older weg made, with its files directly in .weg/. weg does
	// not convert it; the message names weg init, which re-initialises it.
	CodeOldLayout = "old_layout"
	// CodeLegacyState is a .weg/state.json the legacy engine wrote, which
	// this weg cannot read (exit 1). weg init records the bench again.
	CodeLegacyState = "legacy_state"
	// CodeChecksumMismatch is a download whose sha256 is not the one weg
	// pins for it (exit 1). Nothing from it was written.
	CodeChecksumMismatch = "checksum_mismatch"
	// CodeMissingTool is a refusal (exit 3): a tool the environment needs,
	// Nix, devbox or uv, is not installed and weg was not allowed to, or
	// cannot, install it. The message names the command that installs it.
	CodeMissingTool = "missing_tool"
	// CodeNotReleaseBuild is a refusal (exit 3): weg self update replaces
	// only a release build, and this weg was built from source. The hint
	// names go install.
	CodeNotReleaseBuild = "not_release_build"
	// CodeManagedInstall is a refusal (exit 3): Nix or a package manager
	// installed this weg, so weg self update leaves it to that tool. The
	// hint names the command that updates it.
	CodeManagedInstall = "managed_install"
	// CodeNotWritable is a refusal (exit 3): the directory that holds weg
	// cannot be written, so weg self update cannot replace it.
	CodeNotWritable = "not_writable"
	// CodeAttestationFailed is a release whose build provenance attestation
	// gh rejected, or could not check when it was required (exit 1).
	// Nothing was replaced.
	CodeAttestationFailed = "attestation_failed"
)

// Error is a failure with a stable code and an exit status.
type Error struct {
	Code      string
	Message   string
	Hint      string
	Exit      int
	Retryable bool
	Err       error
}

// Error returns the message, followed by the cause when there is one and
// the message does not already end with it.
func (e *Error) Error() string {
	if e.Err == nil {
		return e.Message
	}
	cause := e.Err.Error()
	if strings.HasSuffix(e.Message, cause) {
		return e.Message
	}
	return e.Message + ": " + cause
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Err }

// WithHint returns a copy of e that carries a hint for the user.
func (e *Error) WithHint(hint string) *Error {
	c := *e
	c.Hint = hint
	return &c
}

// Usage reports a misuse of the command line. It exits with ExitUsage.
func Usage(code, msg string) *Error {
	return &Error{Code: code, Message: msg, Exit: ExitUsage}
}

// Refused reports an action that was declined until the user opts in. It
// exits with ExitRefused.
func Refused(code, msg string) *Error {
	return &Error{Code: code, Message: msg, Exit: ExitRefused}
}

// Failure reports an operation that failed, with its cause. It exits with
// ExitFailure.
func Failure(code, msg string, err error) *Error {
	return &Error{Code: code, Message: msg, Exit: ExitFailure, Err: err}
}

// ExitCode maps an error to the process exit status.
func ExitCode(err error) int {
	if err == nil {
		return ExitOK
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Exit
	}
	if errors.Is(err, context.Canceled) {
		return ExitInterrupted
	}
	return ExitFailure
}

// Payload is the JSON shape of an error on standard output.
type Payload struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
}

// ToPayload builds the JSON error payload for err. An error that is not an
// *Error gets the code failure, or interrupted when the context was canceled.
func ToPayload(err error) Payload {
	if err == nil {
		return Payload{}
	}
	var e *Error
	if errors.As(err, &e) {
		return Payload{Error: err.Error(), Code: e.Code, Retryable: e.Retryable}
	}
	if errors.Is(err, context.Canceled) {
		return Payload{Error: err.Error(), Code: CodeInterrupted}
	}
	return Payload{Error: err.Error(), Code: CodeFailure}
}
