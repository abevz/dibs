package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

func TestDiscussionClientRoutes(t *testing.T) {
	for _, tc := range []struct {
		name, method, path string
		call               func(context.Context, *Client) error
	}{
		{"create", "POST", "/v1/discussions", func(ctx context.Context, c *Client) error {
			_, err := c.CreateDiscussion(ctx, core.CreateDiscussionRequest{OperationID: "test-client-operations"})
			return err
		}},
		{"status", "GET", "/v1/discussions/test-1?viewer=a%2Bb", func(ctx context.Context, c *Client) error {
			_, err := c.GetDiscussion(ctx, "test-1", "a+b")
			return err
		}},
		{"round", "GET", "/v1/discussions/test-1/rounds/synthesis", func(ctx context.Context, c *Client) error {
			_, err := c.ReadDiscussionRound(ctx, "test-1", "synthesis", "")
			return err
		}},
		{"note", "POST", "/v1/discussions/test-1/notes", func(ctx context.Context, c *Client) error {
			_, err := c.PostDiscussionNote(ctx, "test-1", core.PostDiscussionNoteRequest{OperationID: "test-client-operations"})
			return err
		}},
		{"advance", "POST", "/v1/discussions/test-1/advance", func(ctx context.Context, c *Client) error {
			_, err := c.AdvanceDiscussionRound(ctx, "test-1", core.AdvanceDiscussionRoundRequest{OperationID: "test-client-operations"})
			return err
		}},
		{"synthesize", "POST", "/v1/discussions/test-1/synthesis", func(ctx context.Context, c *Client) error {
			_, err := c.SynthesizeDiscussion(ctx, "test-1", core.SynthesizeDiscussionRequest{OperationID: "test-client-operations"})
			return err
		}},
		{"close", "POST", "/v1/discussions/test-1/close", func(ctx context.Context, c *Client) error {
			_, err := c.CloseDiscussion(ctx, "test-1", core.CloseDiscussionRequest{OperationID: "test-client-operations"})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != tc.method || r.URL.RequestURI() != tc.path || r.Header.Get("Authorization") != "Bearer test-client-operator" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
				}
				if r.Method == "POST" {
					var args map[string]any
					if err := json.NewDecoder(r.Body).Decode(&args); err != nil || args["operation_id"] != "test-client-operations" {
						t.Errorf("operation ID not forwarded: %v", err)
					}
				}
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(core.APIErrorResponse{Error: core.NewAPIError(core.ErrIdempotencyConflict, "conflict")})
			}))
			defer server.Close()
			c := testClient(t, server)
			c.SetOperatorToken("test-client-operator")
			var err *ClientError
			if got := tc.call(t.Context(), c); !errors.As(got, &err) || err.Code != core.ErrIdempotencyConflict {
				t.Fatalf("error = %v", got)
			}
		})
	}
}
