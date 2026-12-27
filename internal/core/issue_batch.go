package core

import (
	"strconv"
	"strings"

	"github.com/google/uuid"
)

const (
	MaxBatchIssues    = 100
	MaxBatchNotes     = 50
	DefaultBatchNotes = 5
)

// IssueBatch contains each resolved issue once, in first-requested order.
// Lease and note groups are keyed by issue UUID.
type IssueBatch struct {
	Issues  []Issue               `json:"issues"`
	Leases  map[string]IssueLease `json:"leases,omitempty"`
	Notes   map[string][]Note     `json:"notes,omitempty"`
	Missing []string              `json:"missing"`
}

func ValidateIssueBatch(ids []string, noteLimit int) error {
	if len(ids) == 0 || len(ids) > MaxBatchIssues {
		return NewAPIError(ErrValidationFailed, "provide 1 to 100 issue IDs")
	}
	if noteLimit < 0 || noteLimit > MaxBatchNotes {
		return NewAPIError(ErrValidationFailed, "note_limit must be between 0 and 50")
	}
	for _, id := range ids {
		if u, err := uuid.Parse(id); err == nil && u.String() == id {
			continue
		}
		sep := strings.LastIndexByte(id, '-')
		if sep > 0 && sep <= 16 && validProjectKey.MatchString(id[:sep]) {
			seq := id[sep+1:]
			if n, err := strconv.ParseInt(seq, 10, 64); err == nil && n > 0 && strconv.FormatInt(n, 10) == seq {
				continue
			}
		}
		return NewAPIError(ErrValidationFailed, "each id must be a canonical UUID or issue short ID")
	}
	return nil
}
