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
