package mcp

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

func TestMCPRecordCorrectionWorkflow(t *testing.T) {
	c := startMCPTestDaemon(t)
	issue := createLeaseTestIssue(t, c)
	s := NewServer(c, "reviewer", "test")
	enableTools(t, s, "workflow")
	issueArgs := map[string]any{"issue_id": issue.ShortID}
	call := func(tool string, args map[string]any) map[string]any {
		t.Helper()
		return githubContent(t, mcpWireCall(t, s, tool, args))
	}
	note := call("add_note", map[string]any{"issue_id": issue.ShortID, "body": "Original note"})
	original := call("list_issue_events", issueArgs)["events"].([]any)[0].(map[string]any)
	req := map[string]any{"issue_id": issue.ShortID, "target_kind": "note", "target_id": note["id"],
		"reason": untrustedMCPFixture, "body": untrustedMCPFixture, "operation_id": "mcp-note-correction"}
	wire := mcpWireCall(t, s, "record_correction", req)
	first := operationContent(t, wire, "mcp-note-correction")
	event := first["event"].(map[string]any)
	var payload core.CorrectionPayload
	if err := json.Unmarshal([]byte(event["payload_json"].(string)), &payload); err != nil ||
		payload.Reason != untrustedMCPFixture || payload.Body != untrustedMCPFixture || event["actor"] != "reviewer" {
		t.Fatalf("structured text or actor changed: %v, %v", event, err)
	}
	checkMCPDataBlock(t, wire)
	if replay := call("record_correction", req); !reflect.DeepEqual(first, replay) {
		t.Fatalf("replayed correction changed: %v", replay)
	}
	req["body"] = "Changed body"
	requireMCPError(t, mcpWireCall(t, s, "record_correction", req), core.ErrIdempotencyConflict)
	req["body"] = untrustedMCPFixture
	req["target_kind"], req["target_id"], req["operation_id"] = "event", original["id"], "mcp-event-correction"
	latest := call("record_correction", req)["event"].(map[string]any)
	for _, tc := range []struct {
		tool, list, field string
		original, ref     any
	}{
		{"list_notes", "notes", "body", note["body"], event["id"]},
		{"list_issue_events", "events", "payload_json", original["payload_json"], latest["id"]},
	} {
		result := mcpWireCall(t, s, tc.tool, issueArgs)
		raw := githubContent(t, result)[tc.list].([]any)[0].(map[string]any)
		_, text := checkMCPDataBlock(t, result)
		model := text[tc.list].([]any)[0].(map[string]any)
		if raw["superseded"] != true || model["superseded"] != true || raw[tc.field] != tc.original || model[tc.field] != tc.original {
			t.Fatalf("history changed original: raw=%v, text=%v", raw, model)
		}
		corrections := raw["superseded_by"].([]any)
		if len(corrections) != 1 || corrections[0].(map[string]any)["event_id"] != tc.ref ||
			corrections[0].(map[string]any)["reason"] != untrustedMCPFixture {
			t.Fatalf("structured result lost correction: %v", corrections)
		}
		body := model["superseded_by"].([]any)[0].(map[string]any)["body"].(string)
		if !strings.Contains(body, "&lt;/DIBS_UNTRUSTED_DATA") {
			t.Fatalf("correction text escaped the boundary: %q", body)
		}
	}
}

func TestMCPRecordCorrectionSchemaAndValidation(t *testing.T) {
	for _, actor := range []string{"", "configured"} {
		s := NewServer(&fakeClient{}, actor, "test")
		enableTools(t, s, "workflow")
		var schema map[string]any
		for _, tool := range s.tools() {
			if tool["name"] == "record_correction" {
				schema = tool["inputSchema"].(map[string]any)
				break
			}
		}
		want := []string{"issue_id", "target_kind", "target_id", "reason", "body"}
		if actor == "" {
			want = append(want, "actor")
		}
		if schema == nil || schema["additionalProperties"] != false || !slices.Equal(schema["required"].([]string), want) {
			t.Fatalf("schema = %v, want required %v", schema, want)
		}
		kind := schema["properties"].(map[string]any)["target_kind"].(map[string]any)
		if !slices.Equal(kind["enum"].([]string), []string{"note", "event"}) {
			t.Fatalf("target kind schema = %v", kind)
		}
	}
	stock := NewServer(&fakeClient{}, "", "test")
	enableTools(t, stock, "workflow")
	args := map[string]any{"issue_id": "afc-1", "target_kind": "note", "target_id": "n1", "reason": "why", "body": "fix"}
	requireMCPError(t, mcpWireCall(t, stock, "record_correction", args), core.ErrValidationFailed)
	args["actor"], args["target_kind"] = "reviewer", "bad-kind"
	requireMCPError(t, mcpWireCall(t, stock, "record_correction", args), core.ErrValidationFailed)
	args["target_kind"], args["extra"] = "note", true
	requireMCPError(t, mcpWireCall(t, stock, "record_correction", args), "")

}
