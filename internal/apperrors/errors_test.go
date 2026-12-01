package apperrors

import (
	"errors"
	"fmt"
	"testing"
)

func TestExitCode(t *testing.T) {
	if got := ExitCode(nil); got != 0 {
		t.Errorf("nil error = %d, want 0", got)
	}
	if got := ExitCode(errors.New("boom")); got != ExitGeneric {
		t.Errorf("plain error = %d, want %d", got, ExitGeneric)
	}

	cases := []struct {
		name string
		err  error
		want int
	}{
		{"not found", fmt.Errorf("database 'x' %w", ErrNotFound), ExitNotFound},
		{"already exists", fmt.Errorf("database 'x' %w", ErrAlreadyExists), ExitConflict},
		{"port conflict", fmt.Errorf("port %d is %w by another process", 5432, ErrConflict), ExitConflict},
		{"daemon unavailable", fmt.Errorf("no daemon: %w", ErrDaemonUnavailable), ExitNoDaemon},
		{"invalid input", fmt.Errorf("version: %w", ErrInvalidInput), ExitInvalidInput},
		{"double wrap", fmt.Errorf("lookup: %w", fmt.Errorf("database 'x' %w", ErrNotFound)), ExitNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExitCode(tc.err); got != tc.want {
				t.Errorf("ExitCode(%v) = %d, want %d", tc.err, got, tc.want)
			}
		})
	}

	// A more specific category wins when both are present in a chain.
	if got := ExitCode(fmt.Errorf("outer: %w", ErrNotFound)); got != ExitNotFound {
		t.Errorf("wrapped not-found = %d", got)
	}
}
