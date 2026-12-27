package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store"
)

type failingProjectCreator struct{ err error }

func (f failingProjectCreator) CreateProject(context.Context, string, string, string) (core.Project, error) {
	return core.Project{}, f.err
}

func TestCreateProjectStoreErrors(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		err                   error
		status                int
		result, code, message string
	}{
		{"busy", fmt.Errorf("insert: %w", store.ErrBusy), 500, "db_busy", "internal_error", "failed to create project"},
		{"same text", errors.New("database busy"), 500, "transaction_failure", "internal_error", "failed to create project"},
		{"duplicate", fmt.Errorf("insert: %w", store.ErrUniqueConstraint), 409, "", "project_key_taken", "a project with this key already exists"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := handleCreateProject(failingProjectCreator{tc.err}, slog.New(slog.DiscardHandler))
			req := httptest.NewRequest(http.MethodPost, "/v1/projects", strings.NewReader(`{"key":"demo","name":"Demo"}`))
			resp := httptest.NewRecorder()
			handler(resp, req)
			if resp.Code != tc.status || resp.Header().Get("X-Dibs-Result-Code") != tc.result || resp.Header().Get("X-Dibs-Error-Code") != tc.code {
				t.Fatalf("unexpected response: %d %v %s", resp.Code, resp.Header(), resp.Body)
			}
			var body core.APIErrorResponse
			if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Error != core.NewAPIError(tc.code, tc.message) {
				t.Errorf("unexpected error: %+v", body.Error)
			}
		})
	}
}

type summaryStore struct {
	now time.Time
	err error
}

func (s *summaryStore) ListProjectSummaries(_ context.Context, now time.Time) ([]core.ProjectSummary, error) {
	s.now = now
	return []core.ProjectSummary{{Key: "demo", WaitingForOwner: 2}}, s.err
}

func TestListProjectSummaries(t *testing.T) {
	st := &summaryStore{}
	handler := handleListProjectSummaries(st, slog.New(slog.DiscardHandler))
	req := httptest.NewRequest(http.MethodGet, "/v1/projects/summary", nil)
	w := httptest.NewRecorder()
	handler(w, req)
	var body struct{ Projects []core.ProjectSummary }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 || len(body.Projects) != 1 || body.Projects[0].WaitingForOwner != 2 || st.now.IsZero() || st.now.Location() != time.UTC {
		t.Fatalf("response: %d %s, time %v", w.Code, w.Body, st.now)
	}
	st.err = errors.New("private")
	w = httptest.NewRecorder()
	handler(w, req)
	if w.Code != 500 || strings.Contains(w.Body.String(), "private") {
		t.Fatalf("error: %d %s", w.Code, w.Body)
	}
}
