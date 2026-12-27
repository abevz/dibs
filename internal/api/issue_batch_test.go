package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

type batchReader struct {
	ids     []string
	include bool
	limit   int
	err     error
}

func (s *batchReader) GetIssuesBatch(_ context.Context, ids []string, include bool, limit int) (core.IssueBatch, error) {
	s.ids, s.include, s.limit = ids, include, limit
	return core.IssueBatch{Issues: []core.Issue{}, Missing: ids}, s.err
}

func TestGetIssuesBatchValidation(t *testing.T) {
	st := &batchReader{}
	handler := handleGetIssuesBatch(st, slog.New(slog.DiscardHandler))
	get := func(query string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/v1/issues/batch?"+query, nil)
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	for _, query := range []string{"", "id=", "id=x-1&id=", "id=bad", "id=x--1", "id=x-0", "id=x-1+", "id=foo-01", "id=x-1&id=%zz",
		"id=x-1&include_notes=1", "id=x-1&include_notes=true&include_notes=false", "id=x-1&note_limit=",
		"id=x-1&note_limit=-1", "id=x-1&note_limit=51", "id=x-1&note_limit=5&note_limit=3", "id=x-1&extra=1",
		strings.Repeat("id=x-1&", 101)} {
		w := get(query)
		var resp core.APIErrorResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 400 || resp.Error.Code != core.ErrValidationFailed || st.ids != nil {
			t.Fatalf("query %q: %d %s", query, w.Code, w.Body)
		}
	}
	const uuid = "ab12cdef-3204-4252-9731-63b102101234"
	w := get("id=multi-key-2&id=" + uuid + "&include_notes=true&note_limit=50")
	var b core.IssueBatch
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil || w.Code != 200 || !st.include || st.limit != 50 || !slices.Equal(b.Missing, []string{"multi-key-2", uuid}) {
		t.Fatalf("response: %d %s", w.Code, w.Body)
	}
	st.err = errors.New("private")
	if w := get("id=x-1"); w.Code != 500 || strings.Contains(w.Body.String(), "private") {
		t.Fatalf("error: %d %s", w.Code, w.Body)
	}
}
