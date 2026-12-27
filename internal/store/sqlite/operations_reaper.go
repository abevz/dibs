package sqlite

import (
	"context"
	"fmt"
	"time"
)

// ReapOperations scrubs one batch, keeping operation IDs reserved indefinitely.
// The lease check and scrub share a single SQLite write statement. Filter live
// attempts before LIMIT so even the oldest protected claim cannot block progress.
func (s *Store) ReapOperations(ctx context.Context, now time.Time, batchSize int) (_ int, retErr error) {
	defer classifyError(&retErr)
	if batchSize <= 0 {
		batchSize = 200
	}
	stamp := now.UTC().Format(time.RFC3339)
	result, err := s.db.ExecContext(ctx, `
		UPDATE operations
		SET status = 'expired', outcome_json = '',
		    created_short_id = CASE WHEN operation_kind = 'create' AND json_valid(outcome_json)
		        THEN coalesce(json_extract(outcome_json, '$.short_id'), '') ELSE '' END
		WHERE rowid IN (
		    SELECT o.rowid FROM operations o
		    WHERE o.status = 'completed' AND o.retain_until <= ?
		      AND (o.operation_kind != 'claim' OR NOT EXISTS (
		          SELECT 1 FROM leases l
		          WHERE l.issue_id = o.target_id AND l.expires_at > ?
		            AND CASE WHEN json_valid(o.outcome_json) THEN
		                   l.attempt_id = json_extract(o.outcome_json, '$.attempt_id')
		                OR l.lease_generation = json_extract(o.outcome_json, '$.lease_generation')
		                OR l.lease_token = json_extract(o.outcome_json, '$.lease_token')
		                ELSE 1 END
		      ))
		    ORDER BY o.retain_until, o.rowid
		    LIMIT ?
		)`, stamp, stamp, batchSize)
	if err != nil {
		return 0, fmt.Errorf("scrub expired operations: %w", err)
	}
	n, err := result.RowsAffected()
	return int(n), err
}
