package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store"
)

func handleSearchIssues(st store.CoordinatorStore, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		params, err := parseIssueSearch(r.URL.RawQuery)
		if err != nil {
			writeError(w, http.StatusBadRequest, core.ErrValidationFailed, err.Error())
			return
		}
		page, err := st.SearchIssues(r.Context(), params)
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, page)
		case errors.Is(err, context.DeadlineExceeded):
			writeError(w, http.StatusGatewayTimeout, "search_timeout", "issue search page timed out")
		case errors.Is(err, context.Canceled):
			return // The caller canceled the request.
		default:
			logger.Error("failed to search issues", "error", err)
			writeInternalError(w, err, "failed to search issues")
		}
	}
}

func parseIssueSearch(rawQuery string) (core.IssueSearchParams, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil || len(query["q"]) != 1 || len(query["limit"]) > 1 || len(query["after"]) > 1 {
		return core.IssueSearchParams{}, errors.New("expected one q and optional limit and after")
	}
	params := core.IssueSearchParams{Query: query.Get("q"), After: query.Get("after")}
	if query.Has("after") && params.After == "" {
		return core.IssueSearchParams{}, errors.New("after must be a canonical UUID")
	}
	if query.Has("limit") {
		params.Limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || params.Limit < 1 || params.Limit > core.IssueSearchMaxPage {
			return core.IssueSearchParams{}, errors.New("limit must be an integer from 1 to 200")
		}
	}
	params, err = params.Normalize()
	if apiErr, ok := errAsAPIError(err); ok {
		return params, errors.New(apiErr.Message)
	}
	return params, err
}
