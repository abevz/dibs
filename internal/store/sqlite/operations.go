package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/abevz/dibs/internal/core"
)

// OperationRetention is the minimum replay window. After it elapses a
// sweep may scrub the outcome, but never releases the ID for reuse.
const OperationRetention = 30 * 24 * time.Hour

// errOperationRace signals that another transaction committed this
// operation_id (or the underlying row) first. The caller retries once; the
// ledger lookup on that second attempt observes the winner and replays it.
var errOperationRace = errors.New("operation raced a concurrent commit")

// operationRecord represents a committed outcome or its permanent tombstone.
type operationRecord struct {
	Kind           string
	TargetID       string
	Fingerprint    string
	OutcomeJSON    string
	Status         string
	CreatedShortID string
}

// lookupOperation reads a committed operation inside the caller's transaction.
//
// It deliberately runs before any state validation. A replay must return the retained
// original outcome even when current state has moved on — the lease may have
// been released or the issue closed since — because the caller is asking what
// its own committed operation did, not what is true now (AFC-SDD-0159).
func lookupOperation(ctx context.Context, tx *sql.Tx, operationID string) (*operationRecord, error) {
	var rec operationRecord
	err := tx.QueryRowContext(ctx,
		`SELECT operation_kind, target_id, fingerprint, outcome_json, status, created_short_id
		   FROM operations WHERE operation_id = ?`,
		operationID,
	).Scan(&rec.Kind, &rec.TargetID, &rec.Fingerprint, &rec.OutcomeJSON, &rec.Status, &rec.CreatedShortID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup operation: %w", err)
	}
	return &rec, nil
}

// authorizeReplay decides whether a presented request may replay a stored
// operation. Replay requires knowledge of the operation_id AND an exact match
// of kind, target, and canonical fingerprint.
//
// Holder, session_id, and actor are NOT consulted: they are attribution, not
// authentication (AFC-SDD-0154), so they can neither grant nor deny replay on
// their own. They participate only inside the fingerprint, where their effect
// is to make replay stricter — a request that differs in holder is a different
// request and fails closed rather than replaying someone else's outcome.
func authorizeReplay(rec *operationRecord, kind, targetID, fingerprint string) error {
	if rec.Kind != kind {
		return core.NewAPIError(core.ErrIdempotencyConflict,
			"operation_id was already used for a different operation kind: "+rec.Kind)
	}
	if rec.TargetID != targetID {
		return core.NewAPIError(core.ErrIdempotencyConflict,
			"operation_id was already used for a different target")
	}
	if rec.Fingerprint != fingerprint {
		return core.NewAPIError(core.ErrIdempotencyConflict,
			"operation_id was already used with different request arguments")
	}
	// Only disclose the original target and result identity on an exact match.
	// Create and claim also call this gate before their specialized decoders.
	if rec.Status == "expired" {
		target := rec.TargetID
		if rec.CreatedShortID != "" {
			target += " (issue " + rec.CreatedShortID + ")"
		}
		return core.NewAPIError(core.ErrIdempotencyConflict,
			"operation_id already completed for target "+target+"; its cached outcome has expired")
	}
	return nil
}

// recordOperation writes the committed outcome inside the mutation's own
// transaction. There is no pending/in-flight ledger state by construction: if
// the surrounding transaction rolls back, this row disappears with the
// mutation it describes, so the ledger can never report an effect that did not
// commit (AFC-SDD-0159 crash model).
//
// A primary-key violation means a concurrent transaction committed this
// operation_id first; that surfaces as errOperationRace so the caller can
// retry into the replay path instead of producing a second outcome.
func recordOperation(ctx context.Context, tx *sql.Tx, operationID, kind, targetID, actor, fingerprint string, outcome any, now time.Time) error {
	payload, err := json.Marshal(outcome)
	if err != nil {
		return fmt.Errorf("marshal operation outcome: %w", err)
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO operations
		   (operation_id, operation_kind, target_id, actor, fingerprint, status, outcome_json, created_at, retain_until)
		 VALUES (?, ?, ?, ?, ?, 'completed', ?, ?, ?)`,
		operationID, kind, targetID, actor, fingerprint, string(payload),
		now.UTC().Format(time.RFC3339),
		now.UTC().Add(OperationRetention).Format(time.RFC3339),
	)
	if err != nil {
		if isSQLiteConstraintError(err) {
			return errOperationRace
		}
		return fmt.Errorf("record operation: %w", err)
	}
	return nil
}

// decodeClaimOutcome rebuilds the original ClaimResponse from a stored
// outcome. The stored payload includes the lease token, which is why no
// list/read/diagnostic API reads this table: an exact replay is the only way
// to retrieve it.
func decodeClaimOutcome(rec *operationRecord) (core.ClaimResponse, error) {
	var resp core.ClaimResponse
	if err := json.Unmarshal([]byte(rec.OutcomeJSON), &resp); err != nil {
		return core.ClaimResponse{}, fmt.Errorf("decode claim outcome: %w", err)
	}
	return resp, nil
}

func decodeCreateOutcome(rec *operationRecord) (core.Issue, error) {
	var issue core.Issue
	if err := json.Unmarshal([]byte(rec.OutcomeJSON), &issue); err != nil {
		return core.Issue{}, fmt.Errorf("decode create outcome: %w", err)
	}
	return issue, nil
}

// requestFingerprint includes every caller-supplied argument except the
// operation ID itself. Struct JSON has stable field order and no map fields.
func requestFingerprint(req any) string {
	payload, _ := json.Marshal(req)
	return core.OperationFingerprint(map[string]string{"request": string(payload)})
}

func replayOperation[T any](ctx context.Context, tx *sql.Tx, operationID, kind, targetID, fingerprint string) (T, bool, error) {
	var zero T
	if operationID == "" {
		return zero, false, nil
	}
	rec, err := lookupOperation(ctx, tx, operationID)
	if err != nil || rec == nil {
		return zero, false, err
	}
	if err := authorizeReplay(rec, kind, targetID, fingerprint); err != nil {
		return zero, false, err
	}
	var outcome T
	if err := json.Unmarshal([]byte(rec.OutcomeJSON), &outcome); err != nil {
		return zero, false, fmt.Errorf("decode %s outcome: %w", kind, err)
	}
	return outcome, true, nil
}
