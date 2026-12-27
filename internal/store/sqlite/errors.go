package sqlite

import (
	"errors"
	"fmt"

	"github.com/abevz/dibs/internal/store"
	sqliteDriver "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// classifyError runs on return from SQLite operations, after any transaction
// cleanup. This covers errors from helpers, deferred row reads and commits.
// Keep the original error available for diagnostics and avoid double wrapping
// when one operation calls another.
func classifyError(result *error) {
	var driverErr *sqliteDriver.Error
	if *result == nil || !errors.As(*result, &driverErr) {
		return
	}
	var kind error
	switch driverErr.Code() & 0xff {
	case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
		kind = store.ErrBusy
	case sqlite3.SQLITE_CONSTRAINT:
		switch driverErr.Code() {
		case sqlite3.SQLITE_CONSTRAINT_UNIQUE, sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY:
			kind = store.ErrUniqueConstraint
		}
	}
	if kind != nil && !errors.Is(*result, kind) {
		*result = fmt.Errorf("%w: %w", kind, *result)
	}
}
