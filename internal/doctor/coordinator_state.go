package doctor

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/abevz/dibs/internal/core"
)

// CoordinatorStateSource is the read-only coordinator view used for diagnostics.
type CoordinatorStateSource interface {
	ListRepos(context.Context, string) ([]core.Repository, error)
	ListWorktrees(context.Context, string) ([]core.Worktree, error)
	ListIssuesWithFilters(context.Context, core.IssueListParams) ([]core.Issue, error)
}

func EvaluateRegisteredWorktrees(ctx context.Context, src CoordinatorStateSource, daemonReachable bool, stat func(string) (os.FileInfo, error)) Result {
	const name = "Registered worktrees"
	result := Result{Name: name, Status: "WARN"}
	if !daemonReachable {
		result.Message = "Daemon unreachable; could not check registered worktrees"
		return result
	}
	repos, err := src.ListRepos(ctx, "")
	if err != nil {
		result.Message = "Could not list registered repositories: " + err.Error()
		return result
	}
	worktrees, err := src.ListWorktrees(ctx, "")
	if err != nil {
		result.Message = "Could not list registered worktrees: " + err.Error()
		return result
	}
	repoNames := make(map[string]string, len(repos))
	nameCounts := make(map[string]int, len(repos))
	for _, repo := range repos {
		repoNames[repo.ID] = repo.LogicalName
		nameCounts[repo.LogicalName]++
	}

	var missing, inaccessible []string
	var needsManualCheck bool
	pruneRepos := map[string]bool{}
	for _, wt := range worktrees {
		info, err := stat(wt.AbsolutePath)
		if err == nil && info.IsDir() {
			continue
		}
		repo := repoNames[wt.RepositoryID]
		path := wt.AbsolutePath
		if repo != "" {
			path = repo + ":" + path
		}
		if err != nil && !os.IsNotExist(err) {
			inaccessible = append(inaccessible, path)
			continue
		}
		missing = append(missing, path)
		needsManualCheck = needsManualCheck || wt.IsMain || err == nil
		// Prefer a name that will survive the shell, flag parser, and repo
		// query unchanged and resolve to the intended repository.
		_, resolvesAsID := repoNames[repo]
		if repo == "" || nameCounts[repo] > 1 || resolvesAsID || repo == "help" ||
			strings.HasPrefix(repo, "-") || strings.HasPrefix(repo, "~") || url.QueryEscape(repo) != repo {
			repo = wt.RepositoryID
		}
		if repo != "" {
			pruneRepos[repo] = true
		}
	}
	if len(missing) == 0 && len(inaccessible) == 0 {
		result.Status = "ok"
		result.Message = fmt.Sprintf("All %d registered worktrees exist on disk", len(worktrees))
		if len(worktrees) == 0 {
			result.Message = "No registered worktrees"
		}
		return result
	}
	var messages, hints []string
	result.Details = map[string]any{}
	if len(missing) > 0 {
		slices.Sort(missing)
		messages = append(messages, fmt.Sprintf("%d missing registered worktree(s): %s", len(missing), previewList(missing)))
		result.Details["missing"] = missing
		var commands []string
		for repo := range pruneRepos {
			commands = append(commands, "dibs worktree prune --repo "+repo)
		}
		slices.Sort(commands)
		if len(commands) > 0 {
			hints = append(hints, strings.Join(commands, "; "))
		}
	}
	if needsManualCheck {
		hints = append(hints, "Inspect main worktrees and paths occupied by files separately; prune skips them")
	}
	if len(inaccessible) > 0 {
		slices.Sort(inaccessible)
		messages = append(messages, fmt.Sprintf("%d registered worktree path(s) could not be checked: %s", len(inaccessible), previewList(inaccessible)))
		result.Details["inaccessible"] = inaccessible
		hints = append(hints, "Check filesystem access to these paths")
	}
	result.Message = strings.Join(messages, "; ")
	result.Hint = strings.Join(hints, "; ")
	return result
}

func EvaluateStaleLeases(ctx context.Context, src CoordinatorStateSource, daemonReachable bool, now time.Time) Result {
	const name = "Stale leases"
	if !daemonReachable {
		return Result{Name: name, Status: "WARN", Message: "Daemon unreachable; could not check stale in_progress issues"}
	}
	const pageSize = 1000
	var stale []string
	for offset := 0; ; offset += pageSize {
		issues, err := src.ListIssuesWithFilters(ctx, core.IssueListParams{Status: "in_progress", Limit: pageSize, Offset: offset})
		if err != nil {
			return Result{Name: name, Status: "WARN", Message: "Could not list in_progress issues: " + err.Error()}
		}
		for _, issue := range issues {
			if issue.Status != "in_progress" {
				continue
			}
			expiry, err := time.Parse(time.RFC3339, issue.LeaseExpiresAt)
			if issue.Holder == "" || err != nil || !now.Before(expiry) {
				stale = append(stale, issue.ShortID)
			}
		}
		if len(issues) < pageSize {
			break
		}
	}
	if len(stale) == 0 {
		return Result{Name: name, Status: "ok", Message: "No stale in_progress issues without an active lease"}
	}
	slices.Sort(stale)
	return Result{Name: name, Status: "WARN",
		Message: fmt.Sprintf("%d stale in_progress issue(s) with no active lease: %s", len(stale), previewList(stale)),
		Hint:    "Inspect with dibs watch; reclaim or recover with dibs-op issue operator-release <id> --expected-version latest --reason <why>",
		Details: map[string]any{"issues": stale},
	}
}

// previewList keeps text diagnostics readable while Details retains all entries.
func previewList(items []string) string {
	const limit = 5
	if len(items) <= limit {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s, +%d more", strings.Join(items[:limit], ", "), len(items)-limit)
}
