package errors

import (
	"fmt"
	"strings"

	out "github.com/shhac/lib-agent-output"
)

// QueryError is a classified database error with context for LLMs. It IS the
// family's shared output.Error (a type alias, not a wrapper): commands return
// it from RunE and libcli.Run recognizes it via output.As, so fixable_by and
// hint survive to stderr instead of being re-wrapped as a generic agent error.
type QueryError = out.Error

// New creates a QueryError.
func New(message string, fixableBy FixableBy) *QueryError {
	return out.New(message, fixableBy)
}

// Wrap creates a QueryError wrapping an underlying error.
func Wrap(err error, fixableBy FixableBy) *QueryError {
	return out.Wrap(err, fixableBy)
}

// As is a convenience wrapper for errors.As with QueryError.
func As(err error, target **QueryError) bool {
	return out.As(err, target)
}

// ConnTip is the shared "ad-hoc connections" hint appended to connection
// lookup failures. It's defined once so the unknown-connection and
// no-connection-specified messages stay in sync across this package and the
// resolve package.
const ConnTip = "Tip: -c also accepts file paths (e.g. ./data.db) and connection URLs (e.g. postgres://user:pass@host/db)."

// NotFound creates a "not found" error for connections.
func NotFound(alias string, available []string) *QueryError {
	listing := "(none configured)"
	if len(available) > 0 {
		listing = strings.Join(available, ", ")
	}
	return New(
		fmt.Sprintf("Unknown connection '%s'. Available connections: %s. %s", alias, listing, ConnTip),
		FixableByAgent,
	)
}

// Classify turns a driver's error into a classified one. nil stays nil, and an
// error that is already classified is returned as it is, so a second pass
// through a driver's classifier cannot replace the first verdict. Anything
// else goes to classify, which holds what the driver knows about its own
// error codes and messages.
func Classify(err error, classify func(error) error) error {
	if err == nil {
		return nil
	}
	var qerr *QueryError
	if As(err, &qerr) {
		return qerr
	}
	return classify(err)
}
