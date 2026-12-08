package api

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store"
)

func handleRecordCorrection(st store.CoordinatorStore, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		issueID, ok := resolveIssueID(st, w, r)
		if !ok {
			return
		}

		var req core.CreateCorrectionRequest
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, core.ErrValidationFailed, "invalid correction JSON body")
			return
		}
		if err := core.ValidateCreateCorrection(req); err != nil {
			writeError(w, http.StatusBadRequest, core.ErrValidationFailed, err.Error())
			return
		}

		event, err := st.RecordCorrection(r.Context(), issueID, req)
		if err != nil {
			if apiErr, ok := errAsAPIError(err); ok {
				switch apiErr.Code {
				case core.ErrNotFound:
					writeError(w, http.StatusNotFound, apiErr.Code, apiErr.Message)
					return
				case core.ErrValidationFailed:
					writeError(w, http.StatusBadRequest, apiErr.Code, apiErr.Message)
					return
				case core.ErrIdempotencyConflict, core.ErrConflict:
					writeError(w, http.StatusConflict, apiErr.Code, apiErr.Message)
					return
				}
			}
			logger.Error("failed to record correction", "issue_id", issueID, "error", err)
			writeInternalError(w, err, "failed to record correction")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]core.Event{"event": event})
	}
}
