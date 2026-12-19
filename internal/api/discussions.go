package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store"
)

func registerDiscussionRoutes(mux *http.ServeMux, st store.CoordinatorStore, logger *slog.Logger) {
	mux.HandleFunc("POST /v1/discussions", discussionPOST(logger, http.StatusCreated,
		func(ctx context.Context, _ string, req core.CreateDiscussionRequest, _ bool) (core.Discussion, error) {
			return st.CreateDiscussion(ctx, req)
		}))
	mux.HandleFunc("GET /v1/discussions/{issue_id}", discussionHandler(logger, http.StatusOK,
		func(r *http.Request, operator bool) (core.Discussion, error) {
			return st.GetDiscussion(r.Context(), r.PathValue("issue_id"), r.URL.Query().Get("viewer"), operator)
		}))
	mux.HandleFunc("GET /v1/discussions/{issue_id}/rounds/{round}", discussionHandler(logger, http.StatusOK,
		func(r *http.Request, operator bool) (core.DiscussionRound, error) {
			return st.ReadDiscussionRound(r.Context(), r.PathValue("issue_id"), r.PathValue("round"), r.URL.Query().Get("viewer"), operator)
		}))
	mux.HandleFunc("POST /v1/discussions/{issue_id}/notes", discussionPOST(logger, http.StatusCreated,
		func(ctx context.Context, issueID string, req core.PostDiscussionNoteRequest, _ bool) (core.DiscussionMutation, error) {
			return st.PostDiscussionNote(ctx, issueID, req)
		}))
	mux.HandleFunc("POST /v1/discussions/{issue_id}/advance", discussionPOST(logger, http.StatusOK, st.AdvanceDiscussionRound))
	mux.HandleFunc("POST /v1/discussions/{issue_id}/synthesis", discussionPOST(logger, http.StatusOK, st.SynthesizeDiscussion))
	mux.HandleFunc("POST /v1/discussions/{issue_id}/close", discussionPOST(logger, http.StatusOK, st.CloseDiscussion))
}

func discussionPOST[Request, Response any](logger *slog.Logger, status int,
	apply func(context.Context, string, Request, bool) (Response, error),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		operator, ok := discussionOperator(w, r)
		if !ok {
			return
		}
		var req Request
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, core.ErrValidationFailed, "invalid discussion request")
			return
		}
		if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
			writeError(w, http.StatusBadRequest, core.ErrValidationFailed, "expected one discussion request")
			return
		}
		response, err := apply(r.Context(), r.PathValue("issue_id"), req, operator)
		writeDiscussionResult(w, logger, status, response, err)
	}
}

func discussionHandler[Response any](logger *slog.Logger, status int, apply func(*http.Request, bool) (Response, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		operator, ok := discussionOperator(w, r)
		if !ok {
			return
		}
		response, err := apply(r, operator)
		writeDiscussionResult(w, logger, status, response, err)
	}
}

func discussionOperator(w http.ResponseWriter, r *http.Request) (operator, ok bool) {
	values, present := r.Header[http.CanonicalHeaderKey("Authorization")]
	if !present {
		return false, true
	}
	if len(values) != 1 {
		writeError(w, http.StatusForbidden, core.ErrForbidden, "invalid operator authorization")
		return false, false
	}
	operator = checkOperatorToken(w, r)
	return operator, operator
}

func writeDiscussionResult(w http.ResponseWriter, logger *slog.Logger, status int, result any, err error) {
	if err == nil {
		writeJSON(w, status, result)
		return
	}
	var apiErr core.APIError
	if errors.As(err, &apiErr) {
		var status int
		switch apiErr.Code {
		case core.ErrForbidden:
			status = http.StatusForbidden
		case core.ErrConflict, core.ErrIdempotencyConflict:
			status = http.StatusConflict
		case core.ErrNotFound:
			status = http.StatusNotFound
		case core.ErrValidationFailed:
			status = http.StatusBadRequest
		}
		if status != 0 {
			writeAPIError(w, status, apiErr)
			return
		}
	}
	logger.Error("discussion request failed", "error", err)
	writeInternalError(w, err, "discussion request failed")
}
