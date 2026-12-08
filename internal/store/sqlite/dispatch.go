package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/core"
)

func activeControlMap(ctx context.Context, q queryContext) (map[core.ControlTarget]core.ControlSignal, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT c.target_kind, c.target_id, c.revision, c.action, c.reason, c.set_at
		FROM control_changes c
		JOIN (
			SELECT MAX(revision) AS revision FROM control_changes GROUP BY target_kind, target_id
		) latest ON latest.revision = c.revision
		WHERE c.action != 'resume'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	active := make(map[core.ControlTarget]core.ControlSignal)
	for rows.Next() {
		ref := core.ControlRef{}
		signal := core.ControlSignal{Ref: &ref, SetBy: "operator"}
		if err := rows.Scan(&ref.Kind, &ref.ID, &ref.Revision, &signal.Control, &signal.Reason, &signal.SetAt); err != nil {
			return nil, err
		}
		active[ref.ControlTarget] = signal
	}
	return active, rows.Err()
}

func worktreeRepoMap(ctx context.Context, q queryContext, worktreeIDs []string) (map[string]string, error) {
	if len(worktreeIDs) == 0 {
		return nil, nil
	}
	ids, err := json.Marshal(worktreeIDs)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT id, repository_id FROM worktrees WHERE id IN (SELECT value FROM json_each(?))`, string(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	repos := make(map[string]string)
	for rows.Next() {
		var id, repo string
		if err := rows.Scan(&id, &repo); err != nil {
			return nil, err
		}
		repos[id] = repo
	}
	return repos, rows.Err()
}

func issueControlTargets(issue core.Issue, worktreeRepo string, actual controlWorktree) []core.ControlTarget {
	targets := []core.ControlTarget{{Kind: "global"}}
	for _, target := range []core.ControlTarget{
		{Kind: "issue", ID: issue.ID},
		{Kind: "worktree", ID: issue.WorktreeID},
		{Kind: "repo", ID: issue.RepositoryID},
		{Kind: "repo", ID: worktreeRepo},
	} {
		if target.ID != "" && !slices.Contains(targets, target) {
			targets = append(targets, target)
		}
	}
	return scopedControlTargets(targets, actual)
}

func effectiveControlFromMap(active map[core.ControlTarget]core.ControlSignal, targets []core.ControlTarget) core.ControlSignal {
	var effective core.ControlSignal
	for _, target := range targets {
		signal := active[target]
		severity := core.ControlSeverity(signal.Control)
		if severity > core.ControlSeverity(effective.Control) ||
			(severity > 0 && severity == core.ControlSeverity(effective.Control) &&
				core.CompareControlTargets(target, effective.Ref.ControlTarget) < 0) {
			effective = signal
		}
	}
	return effective
}

func evaluateDispatchBlockFromState(issue core.Issue, worktreeRepo string, actual controlWorktree, active map[core.ControlTarget]core.ControlSignal, state attemptCapState, max int) *core.DispatchBlock {
	if isTerminalStatus(issue.Status) {
		return nil
	}
	if len(active) > 0 {
		signal := effectiveControlFromMap(active, issueControlTargets(issue, worktreeRepo, actual))
		if signal.Ref != nil {
			return &core.DispatchBlock{
				Code: core.DispatchBlockOperatorControl, Summary: core.FormatControlDispatchSummary(signal), Control: &signal,
			}
		}
	}
	if state.capped(max) {
		return &core.DispatchBlock{
			Code: core.DispatchBlockAttemptCap, Summary: core.FormatAttemptCapSummary(state.count, max),
			Attempts: state.count, MaxAttempts: max,
		}
	}
	return nil
}

func populateDispatchBlocks(ctx context.Context, q queryContext, issues []core.Issue, now string) ([]core.Issue, error) {
	if len(issues) == 0 {
		return issues, nil
	}
	max, err := config.MaxAutoAttempts()
	if err != nil {
		return nil, err
	}
	active, err := activeControlMap(ctx, q)
	if err != nil {
		return nil, err
	}
	var issueIDs, worktreeIDs []string
	for _, issue := range issues {
		if isTerminalStatus(issue.Status) {
			continue
		}
		if max > 0 {
			issueIDs = append(issueIDs, issue.ID)
		}
		if len(active) > 0 && issue.WorktreeID != "" {
			worktreeIDs = append(worktreeIDs, issue.WorktreeID)
		}
	}
	states, err := attemptCapMap(ctx, q, issueIDs, now)
	if err != nil {
		return nil, err
	}
	repos, err := worktreeRepoMap(ctx, q, worktreeIDs)
	if err != nil {
		return nil, err
	}
	for i := range issues {
		issue := &issues[i]
		issue.DispatchBlock = evaluateDispatchBlockFromState(*issue, repos[issue.WorktreeID], controlWorktree{}, active, states[issue.ID], max)
	}
	return issues, nil
}

func checkDispatchEligibility(ctx context.Context, tx *sql.Tx, issue core.Issue, actual controlWorktree, state attemptCapState, max int, operatorOverride bool) (*core.DispatchBlock, error) {
	if operatorOverride {
		return nil, nil
	}
	active, err := activeControlMap(ctx, tx)
	if err != nil {
		return nil, err
	}
	var repo string
	if len(active) > 0 && issue.WorktreeID != "" {
		err := tx.QueryRowContext(ctx, `SELECT repository_id FROM worktrees WHERE id = ?`, issue.WorktreeID).Scan(&repo)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
	}
	return evaluateDispatchBlockFromState(issue, repo, actual, active, state, max), nil
}
