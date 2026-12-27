package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/core"
	"github.com/google/uuid"
)

type countedAttempt struct {
	generation                     int64
	attemptID, holder, outcome, at string
}

const fastChurnLimit = 5

type attemptCapState struct {
	failures, fastReleases []countedAttempt
	recordedReason         string
	manualBlock            bool
}

func (state attemptCapState) block(max int) *core.DispatchBlock {
	if max <= 0 {
		return nil
	}
	reason, count, limit := core.AttemptCapFailureBudget, len(state.failures), max
	if count < max {
		if len(state.fastReleases) < fastChurnLimit {
			return nil
		}
		reason, count, limit = core.AttemptCapFastChurn, len(state.fastReleases), fastChurnLimit
	}
	return &core.DispatchBlock{
		Code: core.DispatchBlockAttemptCap, Reason: reason, Attempts: count, MaxAttempts: limit,
		Summary: core.FormatAttemptCapSummary(reason, count, limit),
	}
}

func fastRelease(start, end string) bool {
	claimed, err := time.Parse(time.RFC3339, start)
	if err != nil {
		return false
	}
	released, err := time.Parse(time.RFC3339, end)
	return err == nil && !released.Before(claimed) && released.Sub(claimed) < time.Minute
}

func attemptCapMap(ctx context.Context, q queryContext, issueIDs []string, now string) (map[string]attemptCapState, error) {
	if len(issueIDs) == 0 {
		return nil, nil
	}
	ids, err := json.Marshal(issueIDs)
	if err != nil {
		return nil, err
	}
	// Close and reset paths remove any expired lease before a boundary.
	// Keep persisted outcomes first so a surviving duplicate lease cannot
	// replace their metadata when generations are deduplicated.
	rows, err := q.QueryContext(ctx, `
		WITH boundaries AS (
			SELECT j.value AS issue_id, COALESCE((
				SELECT e.sequence FROM events e WHERE e.issue_id = j.value
				AND e.event_type IN ('issue_closed', 'issue_operator_closed', 'attempt_cap_reset')
				ORDER BY e.sequence DESC LIMIT 1
			), 0) AS boundary
			FROM json_each(?) j
		)
		SELECT e.issue_id, e.event_type,
			COALESCE(json_extract(e.payload_json, '$.lease_generation'), 0),
			COALESCE(json_extract(e.payload_json, '$.attempt_id'), ''),
			CASE WHEN e.event_type = 'lease_expired' THEN COALESCE(
				json_extract(e.payload_json, '$.holder'),
				(SELECT claim.actor FROM events claim WHERE claim.issue_id = e.issue_id
					AND claim.event_type = 'issue_claimed' AND claim.sequence < e.sequence
					AND json_extract(claim.payload_json, '$.attempt_id') = json_extract(e.payload_json, '$.attempt_id')
					ORDER BY claim.sequence DESC LIMIT 1),
				'unknown'
			) ELSE e.actor END,
			COALESCE(json_extract(e.payload_json, '$.expired_at'), e.created_at),
			COALESCE(CASE e.event_type
				WHEN 'attempt_cap_reached' THEN json_extract(e.payload_json, '$.reason')
				WHEN 'issue_updated' THEN json_extract(e.payload_json, '$.to_status')
				ELSE json_extract(e.payload_json, '$.end_reason') END, ''),
			CASE WHEN e.event_type = 'issue_released' AND json_extract(e.payload_json, '$.end_reason') = 'released'
			THEN COALESCE((SELECT c.created_at FROM events c
				WHERE c.issue_id = e.issue_id AND c.event_type = 'issue_claimed' AND c.sequence < e.sequence
				AND json_extract(c.payload_json, '$.attempt_id') = json_extract(e.payload_json, '$.attempt_id')
				AND json_extract(c.payload_json, '$.lease_generation') = json_extract(e.payload_json, '$.lease_generation')
				ORDER BY c.sequence DESC LIMIT 1), '') ELSE '' END,
			0 AS source, e.sequence
		FROM boundaries b JOIN events e ON e.issue_id = b.issue_id AND e.sequence > b.boundary
		WHERE e.event_type IN ('lease_expired', 'attempt_cap_reached', 'issue_released', 'issue_operator_released')
			OR (e.event_type = 'issue_updated' AND json_extract(e.payload_json, '$.to_status') IS NOT NULL)
		UNION ALL
		SELECT l.issue_id, 'lease_expired', l.lease_generation, l.attempt_id, l.holder, l.expires_at, 'expired', '', 1, 0
		FROM boundaries b JOIN leases l ON l.issue_id = b.issue_id WHERE l.expires_at <= ?
		ORDER BY source, sequence`, string(ids), now)
	if err != nil {
		return nil, fmt.Errorf("load attempt history: %w", err)
	}
	defer rows.Close()

	type attemptKey struct {
		issueID, legacyAttemptID string
		generation               int64
	}
	seen := make(map[attemptKey]bool)
	states := make(map[string]attemptCapState)
	for rows.Next() {
		var issueID, eventType, reason, claimedAt string
		var attempt countedAttempt
		var source, sequence int64
		if err := rows.Scan(&issueID, &eventType, &attempt.generation, &attempt.attemptID,
			&attempt.holder, &attempt.at, &reason, &claimedAt, &source, &sequence); err != nil {
			return nil, fmt.Errorf("scan attempt history: %w", err)
		}
		state := states[issueID]
		switch eventType {
		case "attempt_cap_reached":
			state.recordedReason = reason
		case "issue_updated":
			state.manualBlock = reason == "blocked"
		default:
			key := attemptKey{issueID: issueID, generation: attempt.generation}
			if attempt.generation == 0 {
				key.legacyAttemptID = attempt.attemptID
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			if eventType == "issue_released" && reason == "released" && fastRelease(claimedAt, attempt.at) {
				attempt.outcome = "fast release"
				state.fastReleases = append(state.fastReleases, attempt)
			} else {
				state.fastReleases = nil
				if state.recordedReason == core.AttemptCapFastChurn {
					state.recordedReason = ""
				}
			}
			if eventType == "lease_expired" || (eventType == "issue_released" && reason == "failed") {
				attempt.outcome = "expired"
				if eventType == "issue_released" {
					attempt.outcome = "failed"
				}
				state.failures = append(state.failures, attempt)
			}
		}
		states[issueID] = state
	}
	return states, rows.Err()
}

func issueAttemptCapState(ctx context.Context, q queryContext, issueID, now string) (attemptCapState, error) {
	states, err := attemptCapMap(ctx, q, []string{issueID}, now)
	return states[issueID], err
}

// The caller owns the issue version increment when ending an attempt.
func capAfterAttempt(ctx context.Context, tx *sql.Tx, issueID, now string) error {
	max, err := config.MaxAutoAttempts()
	if err != nil || max == 0 {
		return err
	}
	state, err := issueAttemptCapState(ctx, tx, issueID, now)
	if err != nil {
		return err
	}
	if block := state.block(max); block != nil {
		return applyAttemptCapInTx(ctx, tx, issueID, state, block, now, 0)
	}
	return nil
}

func applyAttemptCapInTx(ctx context.Context, tx *sql.Tx, issueID string, state attemptCapState, block *core.DispatchBlock, now string, versionIncrement int) error {
	if _, err := tx.ExecContext(ctx, `UPDATE issues SET status = 'blocked', claimed_at = NULL,
		updated_at = ?, version = version + ? WHERE id = ? AND status IN ('open', 'in_progress', 'blocked')`, now, versionIncrement, issueID); err != nil {
		return fmt.Errorf("block capped issue: %w", err)
	}
	if state.recordedReason == block.Reason {
		return nil
	}
	attempts, description := state.failures, "automatic attempts failed or expired"
	if block.Reason == core.AttemptCapFastChurn {
		attempts, description = state.fastReleases, "consecutive releases under 60 seconds"
	}
	var note strings.Builder
	fmt.Fprintf(&note, "ATTEMPT CAP REACHED: %d/%d %s. Automatic dispatch paused.", block.Attempts, block.MaxAttempts, description)
	generations := make([]int64, 0, len(attempts))
	for _, attempt := range attempts {
		fmt.Fprintf(&note, "\n- gen %d (attempt %s, holder %s): %s at %s",
			attempt.generation, attempt.attemptID, attempt.holder, attempt.outcome, attempt.at)
		generations = append(generations, attempt.generation)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO notes(id, issue_id, author, body, created_at)
		VALUES (?, ?, 'system', ?, ?)`, uuid.NewString(), issueID, note.String(), now); err != nil {
		return fmt.Errorf("insert attempt cap note: %w", err)
	}
	return insertEvent(ctx, tx, issueID, "system", "attempt_cap_reached", map[string]any{
		"attempts": block.Attempts, "max_attempts": block.MaxAttempts, "reason": block.Reason, "generations": generations,
		"failure_count": len(state.failures), "fast_release_streak": len(state.fastReleases),
	}, now)
}

func retireExpiredLeaseInTx(ctx context.Context, tx *sql.Tx, issueID, now string) error {
	var attemptID, holder, sessionID, expiresAt, lastHeartbeat string
	var generation, heartbeats int64
	err := tx.QueryRowContext(ctx, `SELECT attempt_id, holder, session_id, expires_at, lease_generation,
		heartbeat_count, last_heartbeat_at FROM leases WHERE issue_id = ? AND expires_at <= ?`, issueID, now).
		Scan(&attemptID, &holder, &sessionID, &expiresAt, &generation, &heartbeats, &lastHeartbeat)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return fmt.Errorf("select expired lease: %w", err)
	}
	if err := insertEvent(ctx, tx, issueID, "system", "lease_expired", map[string]any{
		"attempt_id": attemptID, "lease_generation": generation, "end_reason": "expired",
		"expired_at": expiresAt, "session_id": sessionID, "holder": holder,
		"heartbeat_count": heartbeats, "last_heartbeat_at": lastHeartbeat,
	}, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM leases WHERE issue_id = ? AND expires_at <= ?`, issueID, now); err != nil {
		return fmt.Errorf("delete expired lease: %w", err)
	}
	return nil
}

const operatorResetAttemptsOperation = "operator_reset_attempts"

func (s *Store) OperatorResetAttempts(ctx context.Context, issueID string, req core.OperatorResetAttemptsRequest) (_ core.Issue, retErr error) {
	defer classifyError(&retErr)
	if req.ExpectedVersion != core.LatestIssueVersion && req.ExpectedVersion <= 0 {
		return core.Issue{}, core.NewAPIError(core.ErrValidationFailed, "expected_version is required")
	}
	if err := validateOperatorIdentity(req.Actor, req.Reason); err != nil {
		return core.Issue{}, err
	}
	if err := core.ValidateOperationID(req.OperationID); err != nil {
		return core.Issue{}, core.NewAPIError(core.ErrValidationFailed, err.Error())
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return core.Issue{}, err
	}
	defer tx.Rollback()

	id, err := resolveIssueIDWith(ctx, tx, issueID)
	if err != nil {
		return core.Issue{}, err
	}
	operationID := req.OperationID
	req.OperationID = ""
	fingerprint := requestFingerprint(req)
	if out, found, err := replayOperation[core.Issue](ctx, tx, operationID, operatorResetAttemptsOperation, id, fingerprint); found || err != nil {
		return out, err
	}
	issue, err := readTerminalIssue(ctx, tx, id)
	if err != nil {
		return core.Issue{}, err
	}
	if req.ExpectedVersion != core.LatestIssueVersion && req.ExpectedVersion != issue.Version {
		return core.Issue{}, core.NewAPIError(core.ErrConflict,
			fmt.Sprintf("expected version %d, current version is %d", req.ExpectedVersion, issue.Version))
	}
	if isTerminalStatus(issue.Status) {
		return core.Issue{}, core.NewAPIError(core.ErrConflict, "cannot reset attempts for a terminal issue")
	}

	max, err := config.MaxAutoAttempts()
	if err != nil {
		return core.Issue{}, err
	}
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339)
	state, err := issueAttemptCapState(ctx, tx, id, stamp)
	if err != nil {
		return core.Issue{}, err
	}
	reopened := false
	switch {
	case issue.Status == "in_progress":
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM leases WHERE issue_id = ? AND expires_at <= ?)`, id, stamp).Scan(&reopened)
	case issue.Status == "blocked" && !state.manualBlock && state.recordedReason != "":
		err = tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM leases WHERE issue_id = ? AND expires_at > ?)`, id, stamp).Scan(&reopened)
	}
	if err != nil {
		return core.Issue{}, err
	}
	if err := retireExpiredLeaseInTx(ctx, tx, id, stamp); err != nil {
		return core.Issue{}, err
	}

	if _, err := tx.ExecContext(ctx, `UPDATE issues SET
		status = CASE WHEN ? THEN 'open' ELSE status END,
		claimed_at = CASE WHEN ? THEN NULL ELSE claimed_at END,
		version = version + 1, updated_at = ? WHERE id = ?`, reopened, reopened, stamp, id); err != nil {
		return core.Issue{}, fmt.Errorf("reset attempt window: %w", err)
	}
	if err := insertEvent(ctx, tx, id, req.Actor, "attempt_cap_reset", map[string]any{
		"reason": req.Reason, "previous_attempts": len(state.failures), "max_attempts": max,
		"previous_fast_release_streak": len(state.fastReleases), "reopened": reopened,
	}, stamp); err != nil {
		return core.Issue{}, err
	}

	out, _, err := getIssue(ctx, tx, id, stamp)
	if err != nil {
		return core.Issue{}, err
	}
	if operationID != "" {
		if err := recordOperation(ctx, tx, operationID, operatorResetAttemptsOperation, id, req.Actor, fingerprint, out, now); err != nil {
			return core.Issue{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return core.Issue{}, fmt.Errorf("commit attempt reset: %w", err)
	}
	return out, nil
}
