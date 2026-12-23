package cli

import (
	"errors"

	"github.com/DataDack/ddack-cli/internal/api"
)

// Exit codes. They are part of the CLI's contract and are listed in the README.
const (
	ExitOK          = 0
	ExitError       = 1 // the API refused, or something else went wrong
	ExitUsage       = 2 // wrong flags or arguments; nothing was sent
	ExitAuth        = 3 // not signed in, or the key was refused
	ExitForbidden   = 4 // signed in, but not allowed
	ExitNotFound    = 5
	ExitConflict    = 6
	ExitUnavailable = 7 // rate limited, network trouble or an API outage
	ExitWait        = 8 // --wait: the work failed or did not finish in time
	ExitConfirm     = 9 // not confirmed; nothing was sent
)

// Exit is an error with an exit code.
type Exit struct {
	Code int
	Err  error
}

func (e *Exit) Error() string { return e.Err.Error() }
func (e *Exit) Unwrap() error { return e.Err }

func fail(code int, err error) error {
	if err == nil {
		return nil
	}
	return &Exit{Code: code, Err: err}
}

func usage(err error) error { return fail(ExitUsage, err) }

// classify gives an API or network error its exit code.
func classify(err error) error {
	var x *Exit
	if err == nil || errors.As(err, &x) {
		return err
	}
	var ne *api.NetworkError
	if errors.As(err, &ne) {
		return fail(ExitUnavailable, err)
	}
	var ae *api.Error
	if errors.As(err, &ae) {
		switch {
		case ae.Status == 401:
			return fail(ExitAuth, err)
		case ae.Status == 403:
			return fail(ExitForbidden, err)
		case ae.Status == 404:
			return fail(ExitNotFound, err)
		case ae.Status == 409:
			return fail(ExitConflict, err)
		case ae.Status == 429, ae.Status >= 500:
			return fail(ExitUnavailable, err)
		}
	}
	return fail(ExitError, err)
}
