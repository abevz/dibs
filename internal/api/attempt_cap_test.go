package api

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
	storedb "github.com/abevz/dibs/internal/store/sqlite"
)

func TestAttemptCapHTTPClaimAndReset(t *testing.T) {
	t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", "1")
	t.Setenv("DIBS_OPERATOR_TOKEN", "test-owner")
	srv, db := newTestServer(t)
	st := storedb.NewStore(db)
	ctx := t.Context()
	if _, err := st.CreateProject(ctx, "cap", "Cap", ""); err != nil {
		t.Fatal(err)
	}
	issue, err := st.CreateIssue(ctx, "cap", core.CreateIssueRequest{ScopeKind: "project", Title: "Attempt cap"})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := st.ClaimIssue(ctx, issue.ID, "worker", 30)
	if err != nil {
		t.Fatal(err)
	}
	// Leave the issue in_progress with no active lease so only the cap
	// can exclude it from ready. The sweep would set the status to blocked.
	if _, err := db.ExecContext(ctx, `UPDATE leases SET expires_at = ? WHERE issue_id = ?`,
		time.Now().UTC().Add(-time.Second).Format(time.RFC3339), issue.ID); err != nil {
		t.Fatal(err)
	}

	for _, route := range []string{"/v1/issues/ready", "/v1/issues/" + issue.ShortID, "/v1/issues"} {
		resp, err := srv.Client().Get(srv.URL + route)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			t.Fatalf("GET %s HTTP %d, want 200", route, resp.StatusCode)
		}
		result := decodeJSON[struct {
			Issue  core.Issue   `json:"issue"`
			Issues []core.Issue `json:"issues"`
		}](t, resp)
		if route == "/v1/issues/ready" {
			if len(result.Issues) != 0 {
				t.Fatalf("ready included the capped issue: %+v", result.Issues)
			}
			continue
		}
		got := result.Issue
		if route == "/v1/issues" {
			if len(result.Issues) != 1 {
				t.Fatalf("listed issues: %+v", result.Issues)
			}
			got = result.Issues[0]
		}
		block := got.DispatchBlock
		if got.ID != issue.ID || got.Status != "in_progress" || got.Holder != "" ||
			block == nil || block.Code != core.DispatchBlockAttemptCap ||
			block.Attempts != 1 || block.MaxAttempts != 1 || block.Reason != "failure_budget" || block.Summary != "attempt cap reached (1/1) [failure_budget]" {
			t.Fatalf("GET %s returned issue %+v with block %+v", route, got, block)
		}
	}

	post := func(t *testing.T, route, bearer, body string, status int, code string) *http.Response {
		t.Helper()
		url := srv.URL + "/v1/issues/" + issue.ShortID + "/" + route
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != status {
			out, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			t.Fatalf("%s HTTP %d want %d: %s", route, resp.StatusCode, status, out)
		}
		if code != "" {
			envelope := decodeJSON[core.APIErrorResponse](t, resp)
			if envelope.Error.Code != code {
				t.Fatalf("error=%+v want %s", envelope.Error, code)
			}
			return nil
		}
		return resp
	}

	post(t, "claim", "", `{"holder":"worker"}`, http.StatusConflict, core.ErrAttemptCapReached)
	override := decodeJSON[core.ClaimResponse](t, post(t, "claim", "test-owner",
		`{"holder":"owner","operator_override":true,"override_reason":"inspect"}`, http.StatusOK, ""))
	if override.LeaseGeneration <= claim.LeaseGeneration {
		t.Fatal("override did not create a new generation")
	}

	const reset = `{"actor":"owner","reason":"reviewed","expected_version":-1,"operation_id":"reset-test-window"}`
	for _, tc := range []struct {
		name, token, body string
		status            int
		code              string
	}{
		{"missing token", "", reset, http.StatusForbidden, core.ErrForbidden},
		{"wrong token", "wrong", reset, http.StatusForbidden, core.ErrForbidden},
		{"missing reason", "test-owner", `{"actor":"owner","expected_version":-1}`, http.StatusBadRequest, core.ErrValidationFailed},
		{"missing version", "test-owner", `{"actor":"owner","reason":"reviewed"}`, http.StatusBadRequest, core.ErrValidationFailed},
		{"unknown field", "test-owner", `{"actor":"owner","expected_version":-1,"reason":"reviewed","extra":true}`, http.StatusBadRequest, core.ErrValidationFailed},
		{"two bodies", "test-owner", reset + " {}", http.StatusBadRequest, core.ErrValidationFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			post(t, "operator-reset-attempts", tc.token, tc.body, tc.status, tc.code)
		})
	}
	for range 2 {
		result := decodeJSON[struct {
			Issue core.Issue `json:"issue"`
		}](t, post(t, "operator-reset-attempts", "test-owner", reset, http.StatusOK, ""))
		if result.Issue.ID != issue.ID || result.Issue.DispatchBlock != nil ||
			result.Issue.Status != "in_progress" || result.Issue.Version != override.Version+1 {
			t.Fatalf("reset response=%+v", result.Issue)
		}
	}
	post(t, "operator-reset-attempts", "test-owner", strings.Replace(reset, "reviewed", "changed", 1),
		http.StatusConflict, core.ErrIdempotencyConflict)
}
