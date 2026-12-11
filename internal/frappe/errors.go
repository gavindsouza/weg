package frappe

import "github.com/gavindsouza/weg/internal/errs"

// exceptionError gives an exception from the helper its stable code and
// exit status. The message reads "Frappe <Type>: <message>", and the
// *Exception stays the cause, so Traceback still finds it. The cause is
// set after construction: the layer check reads a frappe type passed into
// errs as errs depending on frappe.
func exceptionError(exc *Exception) *errs.Error {
	msg := "Frappe " + exc.Error()
	var e *errs.Error
	switch exc.Type {
	case "DoesNotExistError":
		e = errs.Failure(errs.CodeNotFound, msg, nil)
	case "PermissionError":
		e = errs.Failure(errs.CodePermissionDenied, msg, nil)
	case "TimestampMismatchError":
		e = errs.Refused(errs.CodeSiteChanged, msg)
	case "WegReadOnlyError":
		e = errs.Refused(errs.CodeReadOnly, msg).WithHint("pass --write")
	case "WegUsageError":
		e = errs.Usage(errs.CodeUsage, msg)
	default:
		e = errs.Failure(errs.CodeFrappeError, msg, nil)
	}
	e.Err = exc
	return e
}
