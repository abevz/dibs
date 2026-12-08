package doctor

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/integration"
)

const integrationCheck = "Integration block"

func checkIntegrationBlocks(ctx context.Context, c *client.Client, e OSExec, daemonReachable bool) []Result {
	var repos []core.Repository
	var err error
	if daemonReachable {
		repos, err = c.ListRepos(ctx, "")
	}

	results := evaluateIntegrationBlocks(e, repos)
	if err != nil {
		return append(results, Result{Name: integrationCheck, Status: "WARN", Message: "Could not list registered repositories"})
	}
	if len(results) == 0 {
		message := "No older blocks found in local registered checkouts"
		if !daemonReachable {
			message = "No older block found in the current checkout; registered checkouts unavailable"
		}
		return []Result{{Name: integrationCheck, Status: "ok", Message: message}}
	}
	return results
}

type integrationCheckout struct {
	path    string
	branch  string
	version string
}

type integrationRepo struct {
	repo      core.Repository
	checkouts []integrationCheckout
}

func evaluateIntegrationBlocks(e OSExec, repos []core.Repository) []Result {
	repos = slices.Clone(repos)
	slices.SortFunc(repos, func(a, b core.Repository) int {
		return cmp.Or(strings.Compare(a.CanonicalGitDir, b.CanonicalGitDir),
			strings.Compare(a.LogicalName, b.LogicalName), strings.Compare(a.ID, b.ID))
	})

	var groups []integrationRepo
	seenDirs := map[string]bool{}
	seenCheckouts := map[string]bool{}
	for _, repo := range repos {
		dir := integrationPath(repo.CanonicalGitDir)
		if seenDirs[dir] {
			continue
		}
		seenDirs[dir] = true
		group := integrationRepo{repo: repo}
		if out, err := e.Command("git", "-C", repo.CanonicalGitDir, "worktree", "list", "--porcelain", "-z"); err == nil {
			for record := range strings.SplitSeq(string(out), "\x00\x00") {
				fields := strings.Split(record, "\x00")
				path, ok := strings.CutPrefix(fields[0], "worktree ")
				if !ok || path == "" || slices.Contains(fields, "bare") {
					continue
				}
				key := integrationPath(path)
				if seenCheckouts[key] {
					continue
				}
				seenCheckouts[key] = true
				checkout := integrationCheckout{path: filepath.Clean(path)}
				for _, field := range fields[1:] {
					if branch, found := strings.CutPrefix(field, "branch refs/heads/"); found {
						checkout.branch = branch
						break
					}
				}
				group.checkouts = append(group.checkouts, checkout)
			}
		}
		groups = append(groups, group)
	}
	groups = includeCurrentIntegrationCheckout(e, groups, seenCheckouts)

	var results []Result
	for _, group := range groups {
		if result, ok := staleIntegrationResult(group); ok {
			results = append(results, result)
		}
	}
	slices.SortFunc(results, func(a, b Result) int { return strings.Compare(a.Message, b.Message) })
	return results
}

func includeCurrentIntegrationCheckout(e OSExec, groups []integrationRepo, seen map[string]bool) []integrationRepo {
	out, err := e.Command("git", "rev-parse", "--show-toplevel")
	if err != nil || len(out) == 0 {
		return groups
	}
	path := filepath.Clean(strings.TrimSuffix(string(out), "\n"))
	if seen[integrationPath(path)] {
		return groups
	}

	checkout := integrationCheckout{path: path}
	if out, err := e.Command("git", "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		checkout.branch = strings.TrimSuffix(string(out), "\n")
	}
	if common := integrationCommonDir(e); common != "" {
		for i, group := range groups {
			dir := group.repo.CanonicalGitDir
			if integrationPath(dir) == common || integrationCommonDir(e, "-C", dir) == common {
				groups[i].checkouts = append(groups[i].checkouts, checkout)
				return groups
			}
		}
	}
	return append(groups, integrationRepo{
		repo: core.Repository{LogicalName: filepath.Base(path)}, checkouts: []integrationCheckout{checkout},
	})
}

func integrationCommonDir(e OSExec, prefix ...string) string {
	out, err := e.Command("git", append(prefix, "rev-parse", "--path-format=absolute", "--git-common-dir")...)
	path := strings.TrimSuffix(string(out), "\n")
	if err != nil || path == "" {
		return ""
	}
	return integrationPath(path)
}

func integrationPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return filepath.Clean(path)
}

func staleIntegrationResult(group integrationRepo) (Result, bool) {
	var stale []integrationCheckout
	for _, checkout := range group.checkouts {
		file := filepath.Join(checkout.path, "AGENTS.md")
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		switch content := string(data); {
		case strings.Contains(content, integration.PreviousMarker):
			checkout.version = "v:2"
		case strings.Contains(content, integration.LegacyBeginMarker):
			checkout.version = "v:1"
		default:
			continue
		}
		stale = append(stale, checkout)
	}
	if len(stale) == 0 {
		return Result{}, false
	}
	rank := func(checkout integrationCheckout) int {
		base := filepath.Base(checkout.path)
		switch {
		case group.repo.DefaultBranch != "" && checkout.branch == group.repo.DefaultBranch:
			return 0
		case base == "main" || base == group.repo.LogicalName:
			return 1
		default:
			return 2
		}
	}
	slices.SortFunc(stale, func(a, b integrationCheckout) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a.path, b.path))
	})

	primary := filepath.Join(stale[0].path, "AGENTS.md")
	version := stale[0].version
	label := group.repo.LogicalName
	if label == "" {
		label = filepath.Base(group.repo.CanonicalGitDir)
	}
	others := make([]string, 0, len(stale)-1)
	for _, checkout := range stale[1:] {
		others = append(others, filepath.Join(checkout.path, "AGENTS.md"))
	}
	slices.Sort(others)
	message := fmt.Sprintf("%s has an older integration block (%s; current v:3)", primary, version)
	if len(others) > 0 {
		message = fmt.Sprintf("%s has an older integration block (%s; current v:3; +%d other stale worktree(s) in %s)", primary, version, len(others), label)
	}
	return Result{Name: integrationCheck, Status: "WARN", Message: message,
		Hint: "Run dibs init in the primary checkout to update AGENTS.md (and refresh or prune older worktrees)",
		Details: map[string]any{
			"repository": label, "primary_path": primary, "version": version,
			"other_count": len(others), "other_paths": others,
		},
	}, true
}
