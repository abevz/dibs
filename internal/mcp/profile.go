package mcp

import (
	"fmt"
	"strings"
)

// ConfigureTools selects additional tool groups before serving requests.
// Core is implicit. Operator authorization is always configured separately.
func (s *Server) ConfigureTools(csv string) error {
	groups := make(map[string]bool)
	if strings.TrimSpace(csv) != "" {
		for part := range strings.SplitSeq(csv, ",") {
			group := strings.TrimSpace(part)
			switch group {
			case "core", "discussions", "artifacts", "github", "workflow", "all":
				groups[group] = true
			default:
				return fmt.Errorf("unknown tool group %q (choose core, discussions, artifacts, github, workflow or all)", group)
			}
		}
	}
	s.groups = groups
	return nil
}

// Both discovery and dispatch use the same gate. Operator discussion tools
// also pass the independent operator check.
func (s *Server) disabledGroup(name string) string {
	var group string
	switch name {
	case "import_issue", "publish_issue", "list_pr_comments":
		group = "github"
	case "list_artifact_roots", "list_artifacts", "create_artifact", "list_issue_links", "list_evidence", "link_artifact", "unlink_artifact":
		group = "artifacts"
	case "list_repositories", "list_worktrees", "add_tag", "remove_tag", "add_dependency", "remove_dependency",
		"list_issue_events", "record_correction":
		group = "workflow"
	default:
		if isDiscussionTool(name) {
			group = "discussions"
		}
	}
	if s.groups["all"] || s.groups[group] {
		return ""
	}
	return group
}
