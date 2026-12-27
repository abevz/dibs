package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store/sqlite"
)

func TestHandoffValidationAndWaitingFilter(t *testing.T) {
	srv, db := newTestServer(t)
	st := sqlite.NewStore(db)
	ctx := t.Context()
	for _, key := range []string{"first", "other"} {
		if _, err := st.CreateProject(ctx, key, key, ""); err != nil {
			t.Fatal(err)
		}
	}
	issue, err := st.CreateIssue(ctx, "first", core.CreateIssueRequest{ScopeKind: "project", Title: "decision", Actor: "worker"})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := st.ClaimIssue(ctx, issue.ID, "worker", 60)
	if err != nil {
		t.Fatal(err)
	}
	post := func(reason string) *http.Response {
		t.Helper()
		body, err := json.Marshal(core.HandoffRequest{LeaseToken: claim.LeaseToken, LeaseGeneration: claim.LeaseGeneration, Note: "decision", Reason: reason, GitContext: &core.HandoffGitContext{Branch: "work"}})
		if err != nil {
			t.Fatal(err)
		}
		resp, err := srv.Client().Post(srv.URL+"/v1/issues/"+issue.ShortID+"/handoff", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	invalid := post("unexpected")
	failure := decodeJSON[core.APIErrorResponse](t, invalid)
	if invalid.StatusCode != http.StatusBadRequest || failure.Error.Code != core.ErrValidationFailed {
		t.Fatalf("invalid reason: %+v", failure)
	}
	result := decodeJSON[core.HandoffResponse](t, post("need_owner"))
	for _, key := range []string{"first", "other"} {
		resp, err := srv.Client().Get(srv.URL + "/v1/issues?waiting_for_owner=true&project=" + key)
		if err != nil {
			t.Fatal(err)
		}
		list := decodeJSON[struct{ Issues []core.Issue }](t, resp).Issues
		if key == "other" {
			if len(list) != 0 {
				t.Fatal("cross-project result")
			}
			continue
		}
		if len(list) != 1 || !list[0].WaitingForOwner {
			t.Fatalf("waiting: %+v", list)
		}
		note := list[0].LastHandoff
		if note == nil || note.ID != result.Note.ID || note.Reason != "need_owner" || note.GitContext == nil || note.GitContext.Branch != "work" || note.AttemptID != claim.AttemptID {
			t.Fatalf("handoff: %+v", note)
		}
	}
}
