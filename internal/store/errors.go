package store

import "errors"

// ErrBusy indicates that database contention prevented an operation.
var ErrBusy = errors.New("database busy")

// ErrUniqueConstraint indicates a duplicate key or other unique value.
var ErrUniqueConstraint = errors.New("unique constraint violation")
