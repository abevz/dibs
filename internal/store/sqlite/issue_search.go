package sqlite

import (
	"context"
	"database/sql/driver"
	"strings"
	"time"

	"github.com/abevz/dibs/internal/core"
	sqliteDriver "modernc.org/sqlite"
)

func init() {
	sqliteDriver.MustRegisterDeterministicScalarFunction("dibs_search_lower", 1,
		func(_ *sqliteDriver.FunctionContext, args []driver.Value) (driver.Value, error) {
			text, _ := args[0].(string)
			return strings.ToLower(text), nil
		})
}

// Keep the ID-only lookahead separate from the window that evaluates text.
// The lazy CASE also keeps discussion notes out of evaluation until reveal.
const issueSearchSQL = `
WITH candidates(id) AS MATERIALIZED (
	SELECT id FROM issues WHERE id COLLATE BINARY > ?
	ORDER BY id COLLATE BINARY LIMIT ?
), examined(id) AS MATERIALIZED (
	SELECT id FROM candidates ORDER BY id COLLATE BINARY LIMIT ?
)
SELECT i.id,
	instr(dibs_search_lower(i.short_id), ?4) > 0,
	instr(dibs_search_lower(i.title), ?4) > 0,
	instr(dibs_search_lower(i.assignee), ?4) > 0,
	instr(dibs_search_lower(coalesce(l.holder, '')), ?4) > 0,
	EXISTS (SELECT 1 FROM issue_tags t WHERE t.issue_id = i.id
		AND instr(dibs_search_lower(t.tag), ?4) > 0),
	instr(dibs_search_lower(i.description), ?4) > 0,
	instr(dibs_search_lower(i.acceptance_criteria), ?4) > 0,
	CASE WHEN i.issue_type <> 'discussion' THEN
		EXISTS (SELECT 1 FROM notes n WHERE n.issue_id = i.id
			AND instr(dibs_search_lower(n.body), ?4) > 0)
	WHEN EXISTS (SELECT 1 FROM discussions d
		WHERE d.issue_id = i.id AND d.round1_revealed_at <> '') THEN
		EXISTS (SELECT 1 FROM discussion_notes n WHERE n.issue_id = i.id
			AND instr(dibs_search_lower(n.body), ?4) > 0)
	ELSE 0 END,
	(SELECT count(*) FROM candidates) > ?3
FROM examined e
JOIN issues i ON i.id = e.id
LEFT JOIN leases l ON l.issue_id = i.id AND l.expires_at > ?5
ORDER BY i.id COLLATE BINARY`

func (s *Store) SearchIssues(ctx context.Context, params core.IssueSearchParams) (_ core.IssueSearchPage, retErr error) {
	defer classifyError(&retErr)
	p, err := params.Normalize()
	if err != nil {
		return core.IssueSearchPage{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, issueSearchSQL, p.After, p.Limit+1, p.Limit,
		strings.ToLower(p.Query), time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return core.IssueSearchPage{}, issueSearchError(ctx, err)
	}
	defer rows.Close()

	fields := [...]core.IssueMatchField{
		core.IssueMatchID, core.IssueMatchTitle, core.IssueMatchAssignee, core.IssueMatchHolder,
		core.IssueMatchTag, core.IssueMatchDesc, core.IssueMatchAC, core.IssueMatchNote,
	}
	page := core.IssueSearchPage{Matches: []core.IssueSearchMatch{}}
	for rows.Next() {
		var id string
		var matched [len(fields)]bool
		var more bool
		if err := rows.Scan(&id, &matched[0], &matched[1], &matched[2], &matched[3],
			&matched[4], &matched[5], &matched[6], &matched[7], &more); err != nil {
			return core.IssueSearchPage{}, issueSearchError(ctx, err)
		}
		match := core.IssueSearchMatch{IssueID: id}
		for i, hit := range matched {
			if hit {
				match.MatchedFields = append(match.MatchedFields, fields[i])
			}
		}
		if len(match.MatchedFields) > 0 {
			page.Matches = append(page.Matches, match)
		}
		if more {
			page.NextCursor = id
		}
	}
	if err := rows.Err(); err != nil {
		return core.IssueSearchPage{}, issueSearchError(ctx, err)
	}
	return page, nil
}

func issueSearchError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
