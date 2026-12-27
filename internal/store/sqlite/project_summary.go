package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/abevz/dibs/internal/core"
)

// Aggregate events by issue first so multiple events never multiply inventory.
// The issue lookup uses idx_events_issue_sequence and excludes global events.
const projectSummarySQL = `
WITH inventory AS (
	SELECT i.id, i.project_id, i.status, i.created_at,
		` + waitingRelease + ` AS waiting,
		MAX(e.created_at) AS last_event_at,
		COUNT(*) FILTER (WHERE e.event_type IN ('issue_closed', 'issue_operator_closed')
			AND e.created_at BETWEEN ?2 AND ?1) AS closed_7d
	FROM issues i
	LEFT JOIN leases l ON l.issue_id = i.id AND l.expires_at > ?1
	LEFT JOIN events e ON e.issue_id = i.id
	GROUP BY i.id
)
SELECT p.id, p.key, p.name, COUNT(i.id),
	COUNT(*) FILTER (WHERE i.status = 'open'),
	COUNT(*) FILTER (WHERE i.status = 'in_progress'),
	COUNT(*) FILTER (WHERE i.status = 'blocked'),
	COUNT(i.waiting),
	COUNT(*) FILTER (WHERE i.status = 'done'),
	COUNT(*) FILTER (WHERE i.status = 'cancelled'),
	COUNT(*) FILTER (WHERE i.status = 'deferred'),
	COALESCE(MAX(i.last_event_at), ''),
	COUNT(*) FILTER (WHERE i.created_at BETWEEN ?2 AND ?1),
	COALESCE(SUM(i.closed_7d), 0)
FROM projects p LEFT JOIN inventory i ON i.project_id = p.id
GROUP BY p.id ORDER BY p.key`

func (s *Store) ListProjectSummaries(ctx context.Context, now time.Time) (_ []core.ProjectSummary, retErr error) {
	defer classifyError(&retErr)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	at := now.UTC().Format(time.RFC3339)
	since := now.UTC().Add(-7 * 24 * time.Hour).Format(time.RFC3339)
	rows, err := tx.QueryContext(ctx, projectSummarySQL, at, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []core.ProjectSummary{}
	index := make(map[string]int)
	for rows.Next() {
		var p core.ProjectSummary
		if err := rows.Scan(&p.ProjectID, &p.Key, &p.Name, &p.Total, &p.Open, &p.InProgress, &p.Blocked,
			&p.WaitingForOwner, &p.Done, &p.Cancelled, &p.Deferred, &p.LastEventAt, &p.Created7d, &p.Closed7d); err != nil {
			return nil, err
		}
		index[p.ProjectID] = len(result)
		result = append(result, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	candidates, err := readyCandidates(ctx, tx, at)
	if err != nil {
		return nil, err
	}
	for _, issue := range candidates {
		if issue.DispatchBlock == nil {
			result[index[issue.ProjectID]].Ready++
		}
	}
	return result, nil
}

// Share the ready list's SQL and dispatch rules without loading descriptions,
// tags, dependency details or notes for the board.
func readyCandidates(ctx context.Context, tx *sql.Tx, at string) ([]core.Issue, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT i.id, i.project_id, i.status, COALESCE(i.repository_id, ''), COALESCE(i.worktree_id, '')
		FROM issues i LEFT JOIN leases l ON l.issue_id = i.id AND l.expires_at > ?
		WHERE `+readyIssuePredicate, at)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var candidates []core.Issue
	for rows.Next() {
		var i core.Issue
		if err := rows.Scan(&i.ID, &i.ProjectID, &i.Status, &i.RepositoryID, &i.WorktreeID); err != nil {
			return nil, err
		}
		candidates = append(candidates, i)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return populateDispatchBlocks(ctx, tx, candidates, at)
}
