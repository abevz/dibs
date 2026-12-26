package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store"
)

func TestJSONBodyLimits(t *testing.T) {
	srv, db := newTestServer(t)
	seedClaimableIssueRow(t, db, "issue-limits", "op-1")
	const project = `{"key":"limits","name":"Limits"}`
	const limit = 1 << 20
	for _, tc := range []struct {
		name, path, body string
		want             int
	}{
		{"unknown", "/v1/issues/op-1/claim", `{"holder":"worker","private-unknown":42}`, 400},
		{"malformed", "/v1/projects", `{"key":`, 400},
		{"null", "/v1/projects", "null", 400},
		{"second value", "/v1/projects", project + " {}", 400},
		{"trailing garbage", "/v1/projects", project + "!", 400},
		{"oversize", "/v1/projects", `{"description":"` + strings.Repeat("x", limit) + `"}`, 413},
		{"oversize padding", "/v1/projects", project + strings.Repeat(" ", limit-len(project)+1), 413},
		{"control limit", "/v1/control/status", "{}" + strings.Repeat(" ", 64<<10), 413},
		{"exact limit", "/v1/projects", project + strings.Repeat(" ", limit-len(project)), 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Stream without Content-Length to exercise the reader limit.
			resp, err := srv.Client().Post(srv.URL+tc.path, "application/json", struct{ *strings.Reader }{strings.NewReader(tc.body)})
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("got %d, want %d", resp.StatusCode, tc.want)
			}
			if tc.want >= 400 {
				got := decodeJSON[core.APIErrorResponse](t, resp)
				if got.Error.Code != core.ErrValidationFailed || strings.Contains(got.Error.Message, "private-unknown") {
					t.Fatalf("unexpected error: %+v", got.Error)
				}
			}
		})
	}
}

type emptyEventStore struct{ store.CoordinatorStore }

func (emptyEventStore) ListGlobalEvents(context.Context, string, int) (core.EventPage, error) {
	return core.EventPage{}, nil
}

func TestWatchEventsFullWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/events?wait_ms=30000", nil)
		resp := httptest.NewRecorder()
		start := time.Now()
		handleWatchEvents(emptyEventStore{}, nil)(resp, req)
		if elapsed := time.Since(start); elapsed < 30*time.Second || elapsed > 30200*time.Millisecond || resp.Code != http.StatusOK {
			t.Fatalf("long poll: %d after %v", resp.Code, elapsed)
		}
	})
}
