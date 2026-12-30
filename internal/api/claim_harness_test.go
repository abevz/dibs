package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

func TestClaimHarnessSessionExport(t *testing.T) {
	server, db := newTestServer(t)
	const issue = "issue-harness"
	seedClaimableIssueRow(t, db, issue, "op-1")
	const id = "550e8400-e29b-41d4-a716-446655440000"
	const body = `{"holder":"worker","session_id":"dibs-claim:v1:host:42","harness":"claude_code","harness_session_id":"` + id + `"}`
	status, claim := claimOverHTTP(t, server.URL, issue, body)
	if status != http.StatusOK {
		t.Fatalf("claim status = %d", status)
	}
	// Repeating all public attribution must not recover a lease.
	status, conflict := claimOverHTTP(t, server.URL, issue, body)
	if status != http.StatusConflict || conflict["lease_token"] != nil {
		t.Fatalf("repeated claim status = %d, want conflict without credentials", status)
	}

	resp, err := http.Get(server.URL + "/v1/export/jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for dec.More() {
		var record struct {
			Type    string     `json:"type"`
			Payload core.Event `json:"payload"`
		}
		if err := dec.Decode(&record); err != nil {
			t.Fatal(err)
		}
		if record.Type != "event" || record.Payload.EventType != "issue_claimed" {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(record.Payload.PayloadJSON), &payload); err != nil {
			t.Fatal(err)
		}
		if payload["harness"] != "claude_code" || payload["harness_session_id"] != id ||
			payload["attempt_id"] != claim["attempt_id"] || payload["session_id"] != "dibs-claim:v1:host:42" {
			t.Fatal("export did not preserve the attempt, harness and process session together")
		}
		return
	}
	t.Fatal("missing issue_claimed in JSONL export")
}

func TestClaimRejectsInvalidHarnessSession(t *testing.T) {
	server, db := newTestServer(t)
	seedClaimableIssueRow(t, db, "issue-harness", "op-1")
	for _, fields := range []string{
		`"harness":"codex"`,
		`"harness_session_id":"550e8400-e29b-41d4-a716-446655440000"`,
		`"harness":"other","harness_session_id":"550e8400-e29b-41d4-a716-446655440000"`,
		`"harness":"claude_code","harness_session_id":"invalid"`,
	} {
		status, _ := claimOverHTTP(t, server.URL, "issue-harness", `{"holder":"worker",`+fields+`}`)
		if status != http.StatusBadRequest {
			t.Errorf("%s: claim status = %d, want 400", fields, status)
		}
	}
}
