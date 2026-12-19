package api

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store/sqlite"
)

func TestDiscussionHTTP(t *testing.T) {
	t.Setenv("DIBS_OPERATOR_TOKEN", "test-discussion-operator")
	server, db := newTestServer(t)
	if _, err := sqlite.NewStore(db).CreateProject(t.Context(), "test", "Test", ""); err != nil {
		t.Fatal(err)
	}
	request := func(t *testing.T, method, path, body, token string, want int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", token)
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("%s %s: got %d want %d, %s, %v", method, path, resp.StatusCode, want, data, err)
		}
		return string(data)
	}

	const base = "/v1/discussions"
	const issue = base + "/test-1"
	const token = "Bearer test-discussion-operator"
	const create = `{"project":"test","title":"Test","brief":"question","participants":["alpha","beta"],"max_rounds":1,"actor":"creator","operation_id":"create-http-test"}`
	const note = `{"round":1,"author":"alpha","body":"private-http-test","operation_id":"post-http-test"}`
	first := request(t, "POST", base, create, "", 201)
	if got := request(t, "POST", base, create, "", 201); got != first {
		t.Fatalf("create replay differs: %s vs %s", got, first)
	}

	for _, tc := range []struct {
		name, method, path, body, token string
		status                          int
		contains                        string
	}{
		{"missing issue", "GET", base + "/missing?viewer=alpha", "", "", 404, core.ErrNotFound},
		{"anonymous blind", "GET", issue, "", "", 400, core.ErrValidationFailed},
		{"bad bearer", "GET", issue + "?viewer=alpha", "", "Bearer wrong", 403, core.ErrForbidden},
		{"unknown field", "POST", issue + "/notes", `{"secret-unknown":"private-http-test"}`, "", 400, core.ErrValidationFailed},
		{"extra JSON", "POST", issue + "/notes", note + " {}", "", 400, core.ErrValidationFailed},
		{"ingress size", "POST", issue + "/notes", note + strings.Repeat(" ", 128<<10), "", 400, core.ErrValidationFailed},
		{"post", "POST", issue + "/notes", note, "", 201, `"byte_len":17`},
		{"replay note", "POST", issue + "/notes", note, "", 201, `"byte_len":17`},
		{"replay conflict", "POST", issue + "/notes", strings.Replace(note, "private-http-test", "changed", 1), "", 409, core.ErrIdempotencyConflict},
		{"blind round", "GET", issue + "/rounds/1?viewer=beta", "", "", 200, `"notes":[]`},
		{"operator status", "GET", issue, "", token, 200, `"submitted_participants":["alpha"]`},
		{"cancel forbidden", "POST", issue + "/close", `{"actor":"owner","resolution":"cancelled","reason":"test"}`, "", 403, core.ErrForbidden},
		{"advance forbidden", "POST", issue + "/advance", `{"actor":"owner","round":1,"reason":"test"}`, "", 403, core.ErrForbidden},
		{"advance operator", "POST", issue + "/advance", `{"actor":"owner","round":1,"reason":"test"}`, token, 200, `"phase":"synthesis"`},
		{"synthesis forbidden", "POST", issue + "/synthesis", `{"actor":"owner","body":"test"}`, "", 403, core.ErrForbidden},
		{"synthesis operator", "POST", issue + "/synthesis", `{"actor":"owner","body":"summary"}`, token, 200, `"status":"done"`},
		{"synthesis read", "GET", issue + "/rounds/synthesis", "", "", 200, `"body":"summary"`},
		{"generic notes remain empty", "GET", "/v1/issues/test-1/notes", "", "", 200, `"notes":[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := request(t, tc.method, tc.path, tc.body, tc.token, tc.status)
			if !strings.Contains(body, tc.contains) || strings.Contains(body, "private-http-test") {
				t.Fatalf("unexpected response: %s", body)
			}
		})
	}
	t.Setenv("DIBS_OPERATOR_TOKEN", "")
	request(t, "GET", issue, "", token, 403)
}
