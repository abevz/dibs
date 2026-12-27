package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestProtocolContextBudget(t *testing.T) {
	h := NewHarness(t) // No daemon.
	quick := h.RunCLI("protocol")
	quick.RequireSuccess(t)
	t.Logf("protocol: %d bytes", len(quick.Stdout))
	if len(quick.Stdout) > 4096 {
		t.Errorf("quick reference exceeds 4096 bytes")
	}
	for _, term := range []string{"issue ready", "issue claim", "issue heartbeat", "issue handoff", "issue close", "issue adopt", "issue run", "issue waiting", "--lease-token", "recovery", "operator", "github", "--full"} {
		if !strings.Contains(quick.Stdout, term) {
			t.Errorf("quick reference missing %q", term)
		}
	}
	full, err := os.ReadFile("../../docs/agent-protocol-v1.md")
	if err != nil {
		t.Fatal(err)
	}
	complete := h.RunCLI("protocol", "--full")
	complete.RequireSuccess(t)
	if complete.Stdout != string(full) {
		t.Error("full protocol differs from canonical file")
	}
	for topic, terms := range map[string][]string{
		"--help":   {"Usage: dibs protocol", "recovery", "operator", "github", "--full"},
		"recovery": {"--token-file", "--retry-last", "issue adopt", "lease_expired", "issue create"},
		"operator": {"dibs-op issue operator-release", "dibs-op control pause", "control resume"},
		"github":   {"issue import", "pr comments", "dibs_untrusted_data", "--public-summary", "issue publish"},
	} {
		r := h.RunCLI("protocol", topic)
		r.RequireSuccess(t)
		for _, term := range terms {
			if !strings.Contains(r.Stdout, term) {
				t.Errorf("protocol %s missing %.60q", topic, term)
			}
		}
		if len(r.Stdout) >= len(full) {
			t.Errorf("protocol %s is not a focused reference", topic)
		}
	}
}

func TestReadyContextBudget(t *testing.T) {
	h := NewHarness(t)
	h.StartDaemon()
	h.SeedProject("demo-app")
	description := strings.Repeat("Concurrent updates can leave the cached issue version stale. ", 8)
	criteria := strings.Repeat("Verify the version on retry and run the concurrency checks. ", 4)
	for i := 1; i <= 23; i++ {
		h.CreateIssue("demo-app", fmt.Sprintf("Refresh issue cache after concurrent update in worker %02d", i),
			"--description", description, "--acceptance", criteria, "--tag", "area/cache", "--external-key", fmt.Sprintf("tracker-%d", i))
	}
	compact := h.RunCLI("issue", "ready", "--json")
	compact.RequireSuccess(t)
	full := h.RunCLI("issue", "ready", "--json", "--full")
	full.RequireSuccess(t)
	t.Logf("23 ready issues: compact %d bytes, full %d bytes", len(compact.Stdout), len(full.Stdout))
	if len(compact.Stdout) > 8192 || len(full.Stdout) <= 8192 {
		t.Error("invalid ready projection budget")
	}
	decode := func(data string) []map[string]any {
		var rows []map[string]any
		if err := json.Unmarshal([]byte(data), &rows); err != nil || len(rows) != 23 {
			t.Fatalf("ready rows = %d, err = %v", len(rows), err)
		}
		return rows
	}
	rows := decode(compact.Stdout)
	for i, issue := range decode(full.Stdout) {
		if issue["description"] != description || issue["acceptance_criteria"] != criteria || issue["scope_kind"] != "project" {
			t.Fatalf("incomplete full row %d", i)
		}
		if rows[i]["project_key"] != "demo-app" {
			t.Fatalf("missing project key: %v", rows[i])
		}
		for _, key := range []string{"id", "short_id", "project_id", "title", "status", "issue_type", "priority", "version", "external_key", "tags"} {
			if issue[key] == nil || !reflect.DeepEqual(rows[i][key], issue[key]) {
				t.Fatalf("row %d: unexpected %s: %v", i, key, rows[i])
			}
		}
		for _, key := range []string{"description", "acceptance_criteria", "last_handoff", "evidence", "dependencies", "scope_kind"} {
			if _, found := rows[i][key]; found {
				t.Fatalf("compact row includes %s", key)
			}
		}
	}
}

func TestMCPContextBudget(t *testing.T) {
	h := NewHarness(t)
	list := func(env string, flags ...string) []string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), timeout)
		defer cancel()
		cmd := h.command(ctx, "dibs-mcp", flags...)
		// Exercise the larger schema where two tools require explicit actors.
		cmd.Env = slices.DeleteFunc(cmd.Env, func(v string) bool { return strings.HasPrefix(v, "DIBS_ACTOR=") })
		if slices.Contains(flags, "--operator") {
			cmd.Env = append(cmd.Env, "DIBS_OPERATOR_TOKEN=scratch-operator")
		}
		if env != "" {
			cmd.Env = append(cmd.Env, "DIBS_MCP_TOOLS="+env)
		}
		cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n")
		wire, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var response struct{ Result json.RawMessage }
		var result struct{ Tools []struct{ Name string } }
		if json.Unmarshal(wire, &response) != nil || json.Unmarshal(response.Result, &result) != nil {
			t.Fatalf("invalid tools/list: %s", wire)
		}
		if env == "" && len(flags) == 0 {
			t.Logf("tools/list: %d tools, %d result bytes, %d wire bytes including newline", len(result.Tools), len(response.Result), len(wire))
			if len(result.Tools) < 10 || len(result.Tools) > 14 || len(wire) > 10240 {
				t.Error("default tools/list outside budget")
			}
		}
		var names []string
		for _, tool := range result.Tools {
			names = append(names, tool.Name)
		}
		return names
	}
	core := list("")
	if !slices.Contains(core, "claim_issue") || slices.Contains(core, "import_issue") {
		t.Fatalf("default tools: %v", core)
	}
	extra := list("github,workflow")
	if !slices.Contains(extra, "import_issue") || !slices.Contains(extra, "add_tag") {
		t.Fatalf("missing env tools: %v", extra)
	}
	override := list("github", "--tools", "discussions,artifacts")
	if !slices.Contains(override, "create_discussion") || !slices.Contains(override, "list_artifacts") ||
		!slices.Contains(override, "list_evidence") || slices.Contains(override, "import_issue") {
		t.Fatalf("incorrect flag override: %v", override)
	}
	operator := list("", "--operator")
	if !slices.Contains(operator, "control_pause") || slices.Contains(operator, "operator_close_discussion") {
		t.Fatalf("operator tools: %v", operator)
	}
	withDiscussions := list("", "--operator", "--tools", "discussions")
	if !slices.Contains(withDiscussions, "operator_close_discussion") {
		t.Fatalf("operator discussion tools missing: %v", withDiscussions)
	}
	r := h.StartMCP().CallTool("import_issue", map[string]any{})
	if !r.IsError || len(r.Content) == 0 || !strings.Contains(r.Content[0].Text, "DIBS_MCP_TOOLS") || !strings.Contains(r.Content[0].Text, "github") {
		t.Fatalf("unexpected disabled tool result: %+v", r)
	}
	cmd := h.command(t.Context(), "dibs-mcp", "--tools", "unknown-group")
	if output, err := cmd.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("unknown-group")) {
		t.Fatalf("invalid group: %s (%v)", output, err)
	}
}
