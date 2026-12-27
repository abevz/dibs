package mcp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func enableTools(t *testing.T, s *Server, csv string) {
	t.Helper()
	if err := s.ConfigureTools(csv); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultToolBudget(t *testing.T) {
	for _, actor := range []string{"", "configured"} {
		s := NewServer(&fakeClient{}, actor, "test")
		reply := s.handleRequest(t.Context(), rpcRequest{ID: json.RawMessage("1"), Method: "tools/list"})
		wire, err := json.Marshal(reply)
		if err != nil {
			t.Fatal(err)
		}
		tools := reply.Result.(map[string]any)["tools"].([]map[string]any)
		t.Logf("actor=%q: %d tools, %d bytes", actor, len(tools), len(wire))
		if len(tools) < 10 || len(tools) > 14 || len(wire) > 10240 {
			t.Error("default tool profile outside context budget")
		}
		var names []string
		for _, tool := range tools {
			names = append(names, tool["name"].(string))
			if tool["name"] == "handoff_issue" {
				schema := tool["inputSchema"].(map[string]any)
				props := schema["properties"].(map[string]any)
				reason := props["reason"].(map[string]any)
				if slices.Contains(schema["required"].([]string), "reason") || reason["default"] != "progress" ||
					!slices.Equal(reason["enum"].([]string), []string{"progress", "review", "need_owner", "blocked", "failed"}) {
					t.Errorf("unexpected handoff reason: %v", schema)
				}
			}
		}
		for _, name := range []string{"health", "list_projects", "list_issues", "list_ready_issues", "get_issue",
			"create_issue", "claim_issue", "heartbeat_issue", "release_issue", "handoff_issue", "update_issue",
			"close_issue", "add_note", "list_notes"} {
			if !slices.Contains(names, name) {
				t.Errorf("missing core tool %s", name)
			}
		}
	}
}

func TestToolGroups(t *testing.T) {
	groups := map[string][]string{
		"github":      {"import_issue", "publish_issue", "list_pr_comments"},
		"artifacts":   {"list_artifact_roots", "list_artifacts", "create_artifact", "list_issue_links", "list_evidence", "link_artifact", "unlink_artifact"},
		"workflow":    {"list_repositories", "list_worktrees", "add_tag", "remove_tag", "add_dependency", "remove_dependency", "list_issue_events", "record_correction"},
		"discussions": {"create_discussion", "get_discussion", "read_discussion_round", "post_discussion_note", "advance_discussion_round", "synthesize_discussion", "close_discussion"},
	}
	for _, csv := range []string{"core", "github", "artifacts", "discussions", "workflow", "github, workflow,github", "all"} {
		t.Run(csv, func(t *testing.T) {
			s := NewServer(&fakeClient{}, "", "test")
			enableTools(t, s, csv)
			var names []string
			for _, tool := range s.tools() {
				name := tool["name"].(string)
				if slices.Contains(names, name) || isOperatorTool(name) {
					t.Fatalf("unexpected tool %s", name)
				}
				names = append(names, name)
			}
			if !slices.Contains(names, "health") {
				t.Error("core missing")
			}
			for group, tools := range groups {
				want := csv == "all" || strings.Contains(csv, group)
				for _, name := range tools {
					if slices.Contains(names, name) != want {
						t.Errorf("%s visibility, want %t", name, want)
					}
					if !want {
						out := mcpWireCall(t, s, name, nil)
						if out["isError"] != true || !strings.Contains(mcpResultText(t, out), "DIBS_MCP_TOOLS="+group) {
							t.Errorf("%s rejection: %v", name, out)
						}
					}
				}
			}
		})
	}
	s := NewServer(&fakeClient{}, "", "test")
	for _, csv := range []string{"all,invalid", "operator", "github,,workflow"} {
		if s.ConfigureTools(csv) == nil {
			t.Errorf("accepted %q", csv)
		}
	}
	s.EnableOperatorControl()
	for _, tool := range s.tools() {
		if isDiscussionTool(tool["name"].(string)) {
			t.Errorf("operator enabled discussion without opt-in")
		}
	}
	out := mcpWireCall(t, s, "operator_close_discussion", nil)
	if out["isError"] != true || !strings.Contains(mcpResultText(t, out), "DIBS_MCP_TOOLS=discussions") {
		t.Errorf("operator discussion bypass: %v", out)
	}
}
