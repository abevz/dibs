package api

import (
	"log/slog"
	"net/http"
	"net/url"
	"strconv"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store"
)

func handleGetIssuesBatch(st store.IssueBatchGetter, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q["include_notes"]) > 1 || len(q["note_limit"]) > 1 {
			writeError(w, http.StatusBadRequest, core.ErrValidationFailed, "expected repeated id and optional include_notes and note_limit")
			return
		}
		for key := range q {
			if key != "id" && key != "include_notes" && key != "note_limit" {
				writeError(w, http.StatusBadRequest, core.ErrValidationFailed, "unknown batch parameter")
				return
			}
		}
		include := q.Get("include_notes") == "true"
		if q.Has("include_notes") && !include && q.Get("include_notes") != "false" {
			writeError(w, http.StatusBadRequest, core.ErrValidationFailed, "include_notes must be true or false")
			return
		}
		limit := 0
		if q.Has("note_limit") {
			limit, err = strconv.Atoi(q.Get("note_limit"))
			if err != nil {
				writeError(w, http.StatusBadRequest, core.ErrValidationFailed, "note_limit must be an integer")
				return
			}
		}
		if err := core.ValidateIssueBatch(q["id"], limit); err != nil {
			apiErr, _ := errAsAPIError(err)
			writeAPIError(w, http.StatusBadRequest, apiErr)
			return
		}
		batch, err := st.GetIssuesBatch(r.Context(), q["id"], include, limit)
		if err != nil {
			logger.Error("failed to read issue batch", "error", err)
			writeInternalError(w, err, "failed to read issue batch")
			return
		}
		writeJSON(w, http.StatusOK, batch)
	}
}
