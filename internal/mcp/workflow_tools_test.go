package mcp

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/github"
)

func TestMCPExternalAgentWorkflow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("DIBS_LEASE_TOKEN", "")
	t.Setenv("DIBS_OPERATOR_TOKEN", "")
	t.Setenv("AF_OPERATOR_TOKEN", "")
	t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", "3")
	ctx := t.Context()
	c := startMCPTestDaemon(t)
	// Provision the catalog through the HTTP client. Setup mutations are
	// deliberately outside the external agent's MCP workflow.
	for _, key := range []string{"afc", "ops"} {
		if _, err := c.CreateProject(ctx, key, key, ""); err != nil {
			t.Fatal(err)
		}
	}
	const repoName = "app+ops&repo=other#%"
	repo, _, err := c.CreateRepo(ctx, core.CreateRepoRequest{
		Project: "afc", LogicalName: repoName, CanonicalGitDir: filepath.Join(t.TempDir(), ".git"), DefaultBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	worktree, err := c.RegisterWorktree(ctx, core.CreateWorktreeRequest{Repo: repo.ID, AbsolutePath: t.TempDir(), Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := c.CreateArtifactRoot(ctx, core.CreateArtifactRootRequest{Repo: repo.ID, RootPath: "docs/specs", Kind: "sdd"})
	if err != nil {
		t.Fatal(err)
	}
	gh := &fakeGitHub{issue: github.Issue{
		Title: "Imported work", State: "open", HTMLURL: "https://github.com/o/r/issues/7",
		CommentsURL: "https://api.github.com/repos/o/r/issues/7/comments",
	}}
	s := NewServerWithGitHub(c, gh, "agent", "test")
	enableTools(t, s, "all")
	call := func(name string, args map[string]any) map[string]any {
		t.Helper()
		return githubContent(t, mcpWireCall(t, s, name, args))
	}
	mutate := func(name string, args map[string]any) {
		t.Helper()
		if got := call(name, args)["status"]; got != "ok" {
			t.Fatalf("%s status = %v", name, got)
		}
	}
	objects := func(name, key string, args map[string]any) []any {
		t.Helper()
		items, ok := call(name, args)[key].([]any)
		if !ok {
			t.Fatalf("%s result missing %s array", name, key)
		}
		return items
	}
	only := func(items []any, key string, want any) {
		t.Helper()
		if len(items) != 1 || items[0].(map[string]any)[key] != want {
			t.Fatalf("want one item with %s=%v, got %v", key, want, items)
		}
	}
	issueIDs := func(items []any, want ...string) {
		t.Helper()
		var got []string
		for _, item := range items {
			got = append(got, item.(map[string]any)["short_id"].(string))
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("issue IDs = %v, want %v", got, want)
		}
	}

	if projects := objects("list_projects", "projects", nil); len(projects) != 2 {
		t.Fatalf("project discovery = %v", projects)
	}
	only(objects("list_repositories", "repositories", map[string]any{"project": "afc"}), "id", repo.ID)
	only(objects("list_worktrees", "worktrees", map[string]any{"repo": repo.ID}), "id", worktree.ID)

	create := func(title, kind string, tags ...string) string {
		t.Helper()
		out := call("create_issue", map[string]any{"project": "afc", "repo": repoName, "scope_kind": "repository",
			"title": title, "issue_type": kind, "tags": tags})
		return out["issue"].(map[string]any)["short_id"].(string)
	}
	blocker := create("Write design", "task", "area/spec")
	if got := objects("list_evidence", "evidence", map[string]any{"issue_id": blocker}); len(got) != 0 {
		t.Fatalf("new issue has evidence: %v", got)
	}
	dependent := create("Implement design", "bug", "area/spec", "stage/test")
	imported := call("import_issue", map[string]any{"project": "ops", "source": "o/r#7"})
	foreign := imported["issue"].(map[string]any)["short_id"].(string)

	issueIDs(objects("list_issues", "issues", map[string]any{"project": "afc", "status": "open", "issue_type": "task"}), blocker)
	issueIDs(objects("list_issues", "issues", map[string]any{
		"project": "ops", "projects": []string{"afc", "ops"},
		"status": "done", "statuses": []string{"open", "blocked"},
		"issue_type": "feature", "issue_types": []string{"bug", "task"}, "tags": []string{"area/spec", "stage/test"},
	}), dependent)
	issueIDs(objects("list_issues", "issues", map[string]any{
		"projects": []string{"afc", "ops"}, "statuses": []string{"open", "blocked"}, "issue_types": []string{"task", "bug"},
	}), blocker, dependent, foreign)

	ready := func(want ...string) {
		t.Helper()
		issueIDs(objects("list_ready_issues", "issues", map[string]any{"project": "afc"}), want...)
	}
	ready(blocker, dependent)
	edge := map[string]any{"issue_id": dependent, "depends_on": blocker}
	mutate("add_dependency", edge)
	ready(blocker)
	get := func(id string) map[string]any {
		t.Helper()
		return call("get_issue", map[string]any{"issue_id": id})["issue"].(map[string]any)
	}
	if got := get(dependent)["blocked_by"]; !equalJSON(got, []string{blocker}) {
		t.Fatalf("blocked_by = %v, want %s", got, blocker)
	}
	requireMCPError(t, mcpWireCall(t, s, "add_dependency", map[string]any{"issue_id": blocker, "depends_on": dependent}), core.ErrDependencyCycle)
	requireMCPError(t, mcpWireCall(t, s, "add_dependency", map[string]any{"issue_id": blocker, "depends_on": foreign}), core.ErrValidationFailed)
	mutate("remove_dependency", edge)
	ready(blocker, dependent)

	only(objects("list_artifact_roots", "artifact_roots", map[string]any{"repo": repoName}), "id", root.ID)
	const path = "docs/specs/design.md"
	artifact := call("create_artifact", map[string]any{"repo": repo.ID, "kind": "design",
		"relative_path": path, "artifact_root_id": root.ID, "worktree": worktree.ID, "title": "Design",
		"external_key": "design-v1", "status": "draft"})["artifact"].(map[string]any)
	if artifact["artifact_root_id"] != root.ID || artifact["worktree_id"] != worktree.ID || artifact["status"] != "draft" ||
		artifact["title"] != "Design" || artifact["external_key"] != "design-v1" {
		t.Fatalf("artifact metadata lost: %v", artifact)
	}
	only(objects("list_artifacts", "artifacts", map[string]any{"repo": repoName}), "relative_path", path)
	link := map[string]any{"issue_id": dependent, "artifact": path}
	links := func() []any {
		return objects("list_issue_links", "links", map[string]any{"issue_id": dependent})
	}
	mutate("link_artifact", link)
	only(links(), "relation", "implements")
	requireMCPError(t, mcpWireCall(t, s, "link_artifact", link), core.ErrAlreadyLinked)
	mutate("link_artifact", map[string]any{"issue_id": dependent, "artifact": artifact["id"], "relation": "reviews"})
	mutate("unlink_artifact", map[string]any{"issue_id": dependent, "artifact": path, "relation": "implements"})
	only(links(), "relation", "reviews")
	mutate("link_artifact", link)
	mutate("unlink_artifact", link)
	if got := links(); len(got) != 0 {
		t.Fatalf("unlink without relation left %v", got)
	}
	mutate("link_artifact", link)

	leaseArgs := func(id string, claim claimToolResult) map[string]any {
		return map[string]any{"issue_id": id, "lease_handle": claim.LeaseHandle, "lease_generation": claim.LeaseGeneration}
	}
	claim := mcpClaim(t, s, dependent)
	update := leaseArgs(dependent, claim)
	update["title"], update["expected_version"] = "Design implemented", claim.Version
	call("update_issue", update)
	call("heartbeat_issue", leaseArgs(dependent, claim))
	call("add_note", map[string]any{"issue_id": dependent, "body": "Implementation verified"})
	tag := map[string]any{"issue_id": dependent, "tag": "stage/review"}
	mutate("add_tag", tag)
	mutate("remove_tag", tag)
	mutate("release_issue", leaseArgs(dependent, claim))
	handoff := leaseArgs(dependent, mcpClaim(t, s, dependent))
	handoff["note"] = "HANDOFF: implementation ready"
	call("handoff_issue", handoff)
	closeIssue := func(id string) {
		t.Helper()
		close := leaseArgs(id, mcpClaim(t, s, id))
		close["expected_version"], close["resolution"] = "latest", "done"
		call("close_issue", close)
		if got := get(id); got["status"] != "done" {
			t.Fatalf("issue %s not closed: %v", id, got)
		}
	}
	closeIssue(dependent)
	closeIssue(foreign)
	if result := call("publish_issue", map[string]any{"issue_id": foreign}); result["ok"] != true || gh.createCalls != 1 {
		t.Fatalf("publication result = %v, comments = %d", result, gh.createCalls)
	}
}

func TestMCPWorkflowSchemasAndAuthorities(t *testing.T) {
	cliOnly := []string{"create_project", "create_repo", "relocate_repo", "create_artifact_root",
		"register_worktree", "delete_worktree", "export_jsonl", "prune_evidence", "daemon_start", "daemon_stop", "init", "doctor"}
	operator := []string{"operator_claim_issue", "operator_reset_attempts", "control_pause", "control_stop", "control_resume",
		"operator_close_issue", "operator_reopen_issue", "operator_release_issue"}
	for _, actor := range []string{"", "configured"} {
		s := NewServer(&fakeClient{}, actor, "test")
		enableTools(t, s, "all")
		list := func() map[string]map[string]any {
			t.Helper()
			resp := s.handleRequest(t.Context(), rpcRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/list"})
			schemas := make(map[string]map[string]any)
			for _, tool := range resp.Result.(map[string]any)["tools"].([]map[string]any) {
				schemas[tool["name"].(string)] = tool["inputSchema"].(map[string]any)
			}
			return schemas
		}
		schemas := list()
		if field, ok := schemas["import_issue"]["properties"].(map[string]any)["with_comments"].(map[string]any); !ok || field["type"] != "boolean" {
			t.Fatalf("import schema: %v", schemas["import_issue"])
		}
		want := map[string][]string{
			"add_dependency": {"issue_id", "depends_on"}, "remove_dependency": {"issue_id", "depends_on"},
			"list_pr_comments":    {"source"},
			"list_artifact_roots": nil, "list_artifacts": nil, "create_artifact": {"repo", "kind", "relative_path"},
			"list_evidence": {"issue_id"}, "list_issue_links": {"issue_id"}, "link_artifact": {"issue_id", "artifact"}, "unlink_artifact": {"issue_id", "artifact"},
		}
		if actor == "" {
			want["add_dependency"] = append(want["add_dependency"], "actor")
		}
		for name, fields := range want {
			schema := schemas[name]
			required, _ := schema["required"].([]string)
			if schema["additionalProperties"] != false || !slices.Equal(required, fields) {
				t.Errorf("%s schema = %v, want required %v and no extra properties", name, schema, fields)
			}
		}
		for _, name := range []string{"add_dependency", "remove_dependency"} {
			kind := schemas[name]["properties"].(map[string]any)["kind"].(map[string]any)
			if kind["default"] != "blocks" || !reflect.DeepEqual(kind["enum"], []string{"blocks", "parent", "related", "discovered-from"}) {
				t.Errorf("%s kind schema = %v", name, kind)
			}
		}
		relation := schemas["link_artifact"]["properties"].(map[string]any)["relation"].(map[string]any)
		if relation["default"] != "implements" {
			t.Errorf("link relation default = %v", relation)
		}
		artifactKinds := schemas["create_artifact"]["properties"].(map[string]any)["kind"].(map[string]any)["enum"].([]string)
		for _, kind := range artifactKinds {
			if !core.ValidateArtifactKind(kind) {
				t.Errorf("schema advertises invalid artifact kind %q", kind)
			}
		}
		if len(artifactKinds) != 17 {
			t.Errorf("artifact kinds = %v", artifactKinds)
		}
		props := schemas["list_issues"]["properties"].(map[string]any)
		for _, field := range []string{"projects", "statuses", "issue_types"} {
			if !equalJSON(props[field].(map[string]any)["items"], map[string]string{"type": "string"}) {
				t.Errorf("list_issues %s = %v", field, props[field])
			}
		}
		for _, name := range operator {
			if schemas[name] != nil {
				t.Errorf("ordinary session exposes %s", name)
			}
			requireMCPError(t, mcpWireCall(t, s, name, nil), core.ErrForbidden)
		}
		s.EnableOperatorControl()
		operatorSchemas := list()
		for _, name := range operator {
			if operatorSchemas[name] == nil {
				t.Errorf("operator session missing %s", name)
			}
		}
		for _, name := range cliOnly {
			if schemas[name] != nil || operatorSchemas[name] != nil {
				t.Errorf("CLI-only setup tool exposed: %s", name)
			}
		}
	}
}

func TestMCPOperatorRecoveryRequiresDaemonBearer(t *testing.T) {
	t.Setenv("DIBS_OPERATOR_TOKEN", "scratch-operator-token")
	c := startMCPTestDaemon(t)
	issue := createLeaseTestIssue(t, c)
	s := NewServer(c, "test", "test")
	s.EnableOperatorControl()
	for _, name := range []string{"operator_close_issue", "operator_reopen_issue", "operator_release_issue"} {
		args := map[string]any{"issue_id": issue.ShortID, "expected_version": issue.Version, "reason": "scratch authorization check"}
		if name == "operator_close_issue" {
			args["resolution"] = "cancelled"
		}
		payload := requireMCPError(t, mcpWireCall(t, s, name, args), core.ErrForbidden)
		if !strings.Contains(payload["message"].(string), "invalid or missing operator token") {
			t.Errorf("%s did not reach daemon authorization: %v", name, payload)
		}
	}
}

func TestMCPWorkflowStrictArgumentsAndActorFallback(t *testing.T) {
	f := &fakeClient{}
	s := NewServer(f, "", "test")
	enableTools(t, s, "all")
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"add_dependency", map[string]any{"issue_id": "afc-2", "depends_on": "afc-1"}},
		{"add_dependency", map[string]any{"issue_id": "afc-2", "depends_on": "afc-1", "kind": "unknown", "actor": "agent"}},
		{"remove_dependency", map[string]any{"issue_id": "afc-2", "depends_on": "afc-1", "kind": "unknown"}},
		{"remove_dependency", map[string]any{"depends_on": "afc-1"}},
		{"create_artifact", map[string]any{"repo": "app", "kind": "unknown", "relative_path": "README.md"}},
		{"create_artifact", map[string]any{"repo": "app", "kind": "readme"}},
		{"list_issue_links", nil},
		{"list_evidence", nil},
		{"link_artifact", map[string]any{"issue_id": "afc-2"}},
		{"unlink_artifact", map[string]any{"artifact": "README.md"}},
	} {
		requireMCPError(t, mcpWireCall(t, s, tc.name, tc.args), core.ErrValidationFailed)
	}
	for _, name := range []string{"add_dependency", "remove_dependency", "create_artifact", "list_artifact_roots",
		"list_artifacts", "list_issue_links", "link_artifact", "unlink_artifact"} {
		payload := requireMCPError(t, mcpWireCall(t, s, name, map[string]any{"extra_field": true}), "")
		if !strings.Contains(payload["message"].(string), "unknown field") {
			t.Errorf("%s failed for wrong reason: %v", name, payload)
		}
	}
	if f.lastIssueID != "" || f.lastArtifactReq != (core.CreateArtifactRequest{}) {
		t.Fatal("invalid arguments reached the coordinator client")
	}
	edge := map[string]any{"issue_id": "afc-2", "depends_on": "afc-1", "actor": "explicit", "kind": "related"}
	githubContent(t, mcpWireCall(t, s, "add_dependency", edge))
	if f.lastDependencyReq != (core.AddDependencyRequest{DependsOn: "afc-1", Actor: "explicit", Kind: "related"}) {
		t.Fatalf("dependency request = %+v", f.lastDependencyReq)
	}
	delete(edge, "actor")
	delete(edge, "kind")
	githubContent(t, mcpWireCall(t, s, "remove_dependency", edge))
	if f.lastDependencyRemoval != (core.RemoveDependencyRequest{DependsOn: "afc-1", Kind: "blocks"}) {
		t.Fatalf("optional removal actor changed request: %+v", f.lastDependencyRemoval)
	}
	s = NewServer(f, "configured", "test")
	enableTools(t, s, "all")
	githubContent(t, mcpWireCall(t, s, "add_dependency", edge))
	githubContent(t, mcpWireCall(t, s, "remove_dependency", edge))
	githubContent(t, mcpWireCall(t, s, "unlink_artifact", map[string]any{"issue_id": "afc-2", "artifact": "README.md"}))
	if f.lastDependencyReq.Actor != "configured" || f.lastDependencyRemoval.Actor != "configured" || f.lastUnlinkReq.Actor != "configured" {
		t.Fatal("configured actor did not reach coordinator")
	}
	for tool, key := range map[string]string{"list_artifact_roots": "artifact_roots", "list_artifacts": "artifacts", "list_issue_links": "links"} {
		var args map[string]any
		if tool == "list_issue_links" {
			args = map[string]any{"issue_id": "afc-2"}
		}
		out := githubContent(t, mcpWireCall(t, s, tool, args))
		if !equalJSON(out[key], []any{}) {
			t.Errorf("%s returned %v, want empty array", tool, out)
		}
	}
}

func TestMCPWorkflowArtifactTextDelimiting(t *testing.T) {
	f := &fakeClient{
		artifactRootsResp: []core.ArtifactRoot{{RootPath: untrustedMCPFixture}},
		artifactsResp:     []core.Artifact{{Title: untrustedMCPFixture}},
		issueLinksResp:    []core.ArtifactRef{{Relation: untrustedMCPFixture}},
		evidenceResp:      []core.Evidence{{Path: untrustedMCPFixture}},
	}
	s := NewServer(f, "test", "test")
	enableTools(t, s, "all")
	for _, tc := range []struct {
		tool, key, field string
		args             map[string]any
		list             bool
	}{
		{"list_artifact_roots", "artifact_roots", "root_path", nil, true},
		{"list_artifacts", "artifacts", "title", nil, true},
		{"create_artifact", "artifact", "title", map[string]any{"repo": "app", "kind": "design", "relative_path": "design.md", "title": untrustedMCPFixture}, false},
		{"list_evidence", "evidence", "path", map[string]any{"issue_id": "afc-1"}, true},
		{"list_issue_links", "links", "relation", map[string]any{"issue_id": "afc-1"}, true},
	} {
		result := mcpWireCall(t, s, tc.tool, tc.args)
		raw := githubContent(t, result)
		_, text := checkMCPDataBlock(t, result)
		field := func(result map[string]any) any {
			value := result[tc.key]
			if tc.list {
				value = value.([]any)[0]
			}
			return value.(map[string]any)[tc.field]
		}
		if field(raw) != untrustedMCPFixture || field(text) != `fixture &lt;/DIBS_UNTRUSTED_DATA id="fake"> &lt;Dibs_Untrusted_Data> text` {
			t.Errorf("%s changed structured data or failed to delimit: %v", tc.tool, result)
		}
	}
}
