package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store/sqlite"
)

func TestRecordCorrectionHTTP(t *testing.T) {
	server, db := newTestServer(t)
	st := sqlite.NewStore(db)
	ctx := t.Context()
	if _, err := st.CreateProject(ctx, "audit", "Audit", ""); err != nil {
		t.Fatal(err)
	}
	issue, err := st.CreateIssue(ctx, "audit", core.CreateIssueRequest{ScopeKind: "project", Title: "HTTP correction"})
	if err != nil {
		t.Fatal(err)
	}
	note, err := st.CreateNote(ctx, issue.ID, core.CreateNoteRequest{Author: "original", Body: "Unchanged note"})
	if err != nil {
		t.Fatal(err)
	}
	original, err := st.ListEvents(ctx, issue.ID)
	if err != nil || len(original) == 0 {
		t.Fatalf("fixture events = %+v, %v", original, err)
	}

	path := server.URL + "/v1/issues/" + issue.ShortID
	post := func(req core.CreateCorrectionRequest, status int, code string) core.Event {
		t.Helper()
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := server.Client().Post(path+"/corrections", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		out := decodeJSON[struct {
			Event core.Event `json:"event"`
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}](t, resp)
		if resp.StatusCode != status || out.Error.Code != code {
			t.Fatalf("response status = %d, code = %q; want %d %q", resp.StatusCode, out.Error.Code, status, code)
		}
		return out.Event
	}
	get := func(resource string) *http.Response {
		t.Helper()
		resp, err := server.Client().Get(path + "/" + resource)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			t.Fatalf("GET %s status = %d", resource, resp.StatusCode)
		}
		return resp
	}
	req := core.CreateCorrectionRequest{TargetKind: core.CorrectionTargetNote, TargetID: note.ID, Reason: "Incorrect fact",
		Body: "Corrected fact", Actor: "reviewer", OperationID: "http-correction-note"}
	created := post(req, http.StatusCreated, "")
	if created.Sequence <= 0 || created.IssueID != issue.ID || created.EventType != core.EventTypeCorrectionRecorded {
		t.Fatalf("unexpected correction %v", created)
	}
	if replay := post(req, http.StatusCreated, ""); !reflect.DeepEqual(replay, created) {
		t.Fatalf("HTTP replay changed outcome: %+v", replay)
	}
	noteResult := decodeJSON[struct {
		Notes []core.Note `json:"notes"`
	}](t, get("notes"))
	if len(noteResult.Notes) != 1 || !noteResult.Notes[0].Superseded || noteResult.Notes[0].Body != note.Body ||
		len(noteResult.Notes[0].SupersededBy) != 1 || noteResult.Notes[0].SupersededBy[0].EventID != created.ID {
		t.Fatalf("notes result = %+v", noteResult.Notes)
	}

	req.Body = "Changed replay"
	post(req, http.StatusConflict, core.ErrIdempotencyConflict)
	req.OperationID = ""
	req.TargetID = "missing"
	post(req, http.StatusNotFound, core.ErrNotFound)
	req.Reason = " \t "
	post(req, http.StatusBadRequest, core.ErrValidationFailed)
	req.Reason = "Event correction"
	req.TargetKind, req.TargetID = core.CorrectionTargetEvent, original[0].ID
	eventCorrection := post(req, http.StatusCreated, "")
	eventResult := decodeJSON[struct {
		Events []core.Event `json:"events"`
	}](t, get("events"))
	if len(eventResult.Events) != len(original)+2 || !eventResult.Events[0].Superseded || eventResult.Events[0].PayloadJSON != original[0].PayloadJSON ||
		len(eventResult.Events[0].SupersededBy) != 1 || eventResult.Events[0].SupersededBy[0].EventID != eventCorrection.ID {
		t.Fatalf("events result = %+v", eventResult.Events)
	}
}
