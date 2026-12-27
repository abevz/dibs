package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/abevz/dibs/internal/core"
)

// GetIssuesBatch resolves both ID forms and reads all groups in one snapshot.
// Each query operates on the requested set, independent of the number of IDs.
func (s *Store) GetIssuesBatch(ctx context.Context, ids []string, includeNotes bool, noteLimit int) (_ core.IssueBatch, retErr error) {
	defer classifyError(&retErr)
	if err := core.ValidateIssueBatch(ids, noteLimit); err != nil {
		return core.IssueBatch{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return core.IssueBatch{}, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339)
	requested, err := json.Marshal(ids)
	if err != nil {
		return core.IssueBatch{}, err
	}
	issues, err := queryIssues(ctx, tx, now, issueWithWaiting+`
		WHERE i.id IN (SELECT value FROM json_each(?2))
		   OR i.short_id IN (SELECT value FROM json_each(?2))`, now, string(requested))
	if err != nil {
		return core.IssueBatch{}, err
	}
	batch := core.IssueBatch{Issues: []core.Issue{}, Missing: []string{}}
	byID := make(map[string]*core.Issue)
	for i := range issues {
		issue := &issues[i]
		byID[issue.ID], byID[issue.ShortID] = issue, issue
	}
	var resolved, ordinary []string
	seen := make(map[string]bool)
	for _, id := range ids {
		issue := byID[id]
		if issue == nil {
			batch.Missing = append(batch.Missing, id)
			continue
		}
		if seen[issue.ID] {
			continue
		}
		seen[issue.ID] = true
		resolved = append(resolved, issue.ID)
		if issue.IssueType != core.DiscussionIssueType {
			ordinary = append(ordinary, issue.ID)
		}
	}
	if len(resolved) == 0 {
		return batch, nil
	}
	keys, err := json.Marshal(resolved)
	if err != nil {
		return core.IssueBatch{}, err
	}
	batch.Leases, err = batchLeases(ctx, tx, string(keys), now)
	if err != nil {
		return core.IssueBatch{}, err
	}
	evidence, err := queryEvidence(ctx, tx, " WHERE issue_id IN (SELECT value FROM json_each(?))", string(keys))
	if err != nil {
		return core.IssueBatch{}, err
	}
	for _, e := range evidence {
		i := byID[e.IssueID]
		i.Evidence = append(i.Evidence, e)
	}
	noteKeys, err := json.Marshal(ordinary)
	if err != nil {
		return core.IssueBatch{}, err
	}
	if err := batchHandoffs(ctx, tx, string(noteKeys), byID); err != nil {
		return core.IssueBatch{}, err
	}
	for _, id := range resolved {
		batch.Issues = append(batch.Issues, *byID[id])
	}
	if includeNotes {
		if noteLimit == 0 {
			noteLimit = core.DefaultBatchNotes
		}
		notes, err := batchNotes(ctx, tx, string(noteKeys), noteLimit)
		if err != nil {
			return core.IssueBatch{}, err
		}
		batch.Notes = make(map[string][]core.Note, len(resolved))
		for _, id := range resolved {
			batch.Notes[id] = []core.Note{}
		}
		for _, n := range notes {
			batch.Notes[n.IssueID] = append(batch.Notes[n.IssueID], n)
		}
	}
	return batch, nil
}

func batchLeases(ctx context.Context, tx *sql.Tx, keys, now string) (map[string]core.IssueLease, error) {
	rows, err := tx.QueryContext(ctx, `SELECT issue_id,holder,lease_generation,expires_at,attempt_id,session_id
		FROM leases WHERE issue_id IN (SELECT value FROM json_each(?)) AND expires_at>?`, keys, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	leases := make(map[string]core.IssueLease)
	for rows.Next() {
		var id string
		var l core.IssueLease
		if err := rows.Scan(&id, &l.Holder, &l.LeaseGeneration, &l.ExpiresAt, &l.AttemptID, &l.SessionID); err != nil {
			return nil, err
		}
		leases[id] = l
	}
	return leases, rows.Err()
}

// Match GetIssue's recovery history even after a wait has been consumed.
func batchHandoffs(ctx context.Context, tx *sql.Tx, keys string, byID map[string]*core.Issue) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT n.issue_id, `+handoffPayload+`, n.body, n.author, n.created_at
		FROM json_each(?) j CROSS JOIN notes n
		WHERE n.rowid = (SELECT rowid FROM notes WHERE issue_id=j.value
			AND substr(body,1,8)='HANDOFF:' ORDER BY rowid DESC LIMIT 1)`, keys)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, payload, body, author, created string
		if err := rows.Scan(&id, &payload, &body, &author, &created); err != nil {
			return err
		}
		if i := byID[id]; i.LastHandoff == nil {
			i.LastHandoff, err = handoffNote(payload, body, author, created, id)
			if err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

// Select only the top row IDs per issue before reading potentially large bodies.
func batchNotes(ctx context.Context, tx *sql.Tx, keys string, limit int) ([]core.Note, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT n.id, n.issue_id, n.author, n.body, n.created_at
		FROM json_each(?) j CROSS JOIN notes n
		WHERE n.rowid IN (SELECT rowid FROM notes WHERE issue_id=j.value
			ORDER BY created_at DESC, rowid DESC LIMIT ?)
		ORDER BY n.created_at DESC,n.rowid DESC`, keys, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var notes []core.Note
	for rows.Next() {
		var n core.Note
		if err := rows.Scan(&n.ID, &n.IssueID, &n.Author, &n.Body, &n.CreatedAt); err != nil {
			return nil, err
		}
		notes = append(notes, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return notes, enrichNoteCorrections(ctx, tx, keys, notes)
}
