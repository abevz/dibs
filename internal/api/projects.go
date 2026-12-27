package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store"
)

func handleCreateProject(st store.ProjectCreator, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Key         string `json:"key"`
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if !decodeJSONBody(w, r, &body, maxJSONBodyBytes) {
			return
		}

		if err := core.ValidateCreateProject(body.Key, body.Name); err != nil {
			writeError(w, http.StatusBadRequest, core.ErrValidationFailed, err.Error())
			return
		}

		project, err := st.CreateProject(r.Context(), body.Key, body.Name, body.Description)
		if err != nil {
			logger.Error("failed to create project", "key", body.Key, "error", err)
			// Detect unique constraint violation on key.
			if errors.Is(err, store.ErrUniqueConstraint) {
				writeError(w, http.StatusConflict, "project_key_taken",
					"a project with this key already exists")
				return
			}
			writeInternalError(w, err, "failed to create project")
			return
		}

		writeJSON(w, http.StatusCreated, map[string]core.Project{"project": project})
	}
}

func handleListProjects(st store.ProjectLister, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		projects, err := st.ListProjects(r.Context())
		if err != nil {
			logger.Error("failed to list projects", "error", err)
			writeInternalError(w, err, "failed to list projects")
			return
		}

		writeJSON(w, http.StatusOK, map[string][]core.Project{"projects": projects})
	}
}

func handleListProjectSummaries(st store.ProjectSummaryLister, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		projects, err := st.ListProjectSummaries(r.Context(), time.Now().UTC())
		if err != nil {
			logger.Error("failed to summarize projects", "error", err)
			writeInternalError(w, err, "failed to summarize projects")
			return
		}
		writeJSON(w, http.StatusOK, map[string][]core.ProjectSummary{"projects": projects})
	}
}
