// Package apperrors defines the small set of operational error categories the
// CLI exposes to scripts. Commands wrap these sentinels with %w; main maps the
// outermost matching category to a documented exit code.
package apperrors

import "errors"

var (
	// ErrNotFound means the requested database, file, or snapshot is absent.
	ErrNotFound = errors.New("not found")
	// ErrAlreadyExists means the name is already taken by another resource.
	ErrAlreadyExists = errors.New("already exists")
	// ErrConflict means a required resource (e.g. a TCP port) is unavailable.
	ErrConflict = errors.New("already in use")
	// ErrDaemonUnavailable means no Docker-compatible daemon answered.
	ErrDaemonUnavailable = errors.New("container daemon unavailable")
	// ErrInvalidInput means the caller supplied invalid arguments or state.
	ErrInvalidInput = errors.New("invalid input")
)

// Exit codes returned by the xmdb binary. 1 stays the generic fallback for
// everything without a category, so scripts can distinguish "resource state"
// failures from real crashes.
const (
	ExitGeneric      = 1
	ExitNotFound     = 2
	ExitConflict     = 3
	ExitNoDaemon     = 4
	ExitInvalidInput = 5
)

// ExitCode maps an error chain to a CLI exit code. It uses errors.Is, so any
// amount of %w wrapping is handled.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	switch {
	case errors.Is(err, ErrNotFound):
		return ExitNotFound
	case errors.Is(err, ErrAlreadyExists), errors.Is(err, ErrConflict):
		return ExitConflict
	case errors.Is(err, ErrDaemonUnavailable):
		return ExitNoDaemon
	case errors.Is(err, ErrInvalidInput):
		return ExitInvalidInput
	default:
		return ExitGeneric
	}
}
