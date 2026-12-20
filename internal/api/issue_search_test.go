package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store/sqlite"
	"github.com/abevz/dibs/internal/testsocket"
	"github.com/abevz/dibs/migrations"
)

func TestDaemonIssueSearchVisibilityAndValidation(t *testing.T) {
	const token = "scratch-issue-search-operator"
	t.Setenv("DIBS_OPERATOR_TOKEN", token)
	t.Setenv("DIBS_INTERNAL_AUTOSTART", "")
	dbPath := filepath.Join(t.TempDir(), "search.db")
	socket := testsocket.Path(t)
	db, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := sqlite.Migrate(t.Context(), db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	st := sqlite.NewStore(db)
	if _, err := st.CreateProject(t.Context(), "demo", "Demo", ""); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- RunDaemon(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)),
			config.Config{DBPath: dbPath, SocketPath: socket}, st)
	}()
	hc := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}
	t.Cleanup(func() {
		hc.CloseIdleConnections()
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, err := hc.Get("http://unix/v1/health")
		if err == nil {
			_ = resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	request := func(method, path, body, bearer string, code int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, "http://unix"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != code {
			t.Fatalf("%s %s => %d / %s (%v); want %d", method, path, resp.StatusCode, data, err, code)
		}
		return string(data)
	}

	var discussion core.Discussion
	created := request("POST", "/v1/discussions",
		`{"project":"demo","title":"sharedterm","brief":"public brief","participants":["alpha","beta"],"max_rounds":1,"actor":"creator","operation_id":"create-search-test"}`,
		"", http.StatusCreated)
	if err := json.Unmarshal([]byte(created), &discussion); err != nil || discussion.Issue.ID == "" {
		t.Fatalf("create search discussion: %s (%v)", created, err)
	}
	id := discussion.Issue.ID
	discussionPath := "/v1/discussions/" + id
	stamp := "2026-07-03T19:35:00Z"
	if _, err := db.ExecContext(t.Context(),
		"INSERT INTO notes(id, issue_id, author, body, created_at) VALUES ('generic', ?, 'tester', 'genericsecret', ?)", id, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(),
		"INSERT INTO events(id, issue_id, actor, event_type, payload_json, created_at) VALUES ('event', ?, 'tester', 'fixture', '{\"body\":\"eventsecret\"}', ?)", id, stamp); err != nil {
		t.Fatal(err)
	}
	// A discussion issue with no discussion metadata must fail closed as well.
	missing, err := st.CreateIssue(t.Context(), "demo", core.CreateIssueRequest{ScopeKind: "project", Title: "orphan"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), "UPDATE issues SET issue_type='discussion' WHERE id=?", missing.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(),
		"INSERT INTO notes(id, issue_id, author, body, created_at) VALUES ('orphan', ?, 'tester', 'orphannotesecret', ?)", missing.ID, stamp); err != nil {
		t.Fatal(err)
	}
	variants := []struct{ suffix, bearer string }{
		{"", ""}, {"&viewer=alpha", ""}, {"&viewer=beta", token}, {"", token},
	}
	search := func(term, suffix, bearer string) string {
		return request("GET", "/v1/issues/search?q="+url.QueryEscape(term)+suffix, "", bearer, http.StatusOK)
	}
	var baseline []string
	for _, v := range variants {
		baseline = append(baseline, search("positionsecret", v.suffix, v.bearer),
			search("sharedterm", v.suffix, v.bearer))
	}
	request("POST", discussionPath+"/notes",
		`{"round":1,"author":"alpha","body":"positionsecret sharedterm","operation_id":"search-position"}`,
		"", http.StatusCreated)
	for i, v := range variants {
		if got := search("positionsecret", v.suffix, v.bearer); got != baseline[2*i] ||
			strings.TrimSpace(got) != `{"matches":[]}` {
			t.Fatalf("blind note changed full page: %q vs %q", got, baseline[2*i])
		}
		want := `{"matches":[{"issue_id":"` + id + `","matched_fields":["title"]}]}`
		if got := search("sharedterm", v.suffix, v.bearer); got != baseline[2*i+1] ||
			strings.TrimSpace(got) != want {
			t.Fatalf("blind note changed title result: %q vs %q", got, baseline[2*i+1])
		}
	}
	request("POST", discussionPath+"/advance", `{"actor":"owner","round":1,"reason":"test reveal"}`,
		token, http.StatusOK)
	revealed := search("positionsecret", "", "")
	var page core.IssueSearchPage
	if err := json.Unmarshal([]byte(revealed), &page); err != nil || len(page.Matches) != 1 ||
		page.Matches[0].IssueID != id ||
		!slices.Equal(page.Matches[0].MatchedFields, []core.IssueMatchField{core.IssueMatchNote}) {
		t.Fatalf("search after reveal: %s (%v)", revealed, err)
	}
	for _, hidden := range []string{"genericsecret", "eventsecret", "orphannotesecret"} {
		if got := search(hidden, "", token); strings.TrimSpace(got) != `{"matches":[]}` {
			t.Fatalf("excluded source %q returned %s", hidden, got)
		}
	}
	for _, query := range []string{
		"", "q=", "q=%FF", "q=%ZZ", "q=%E2%80%83", "q=a&q=b",
		"q=" + strings.Repeat("x", 257), "q=x&limit=0", "q=x&limit=201",
		"q=x&limit=", "q=x&limit=1.5", "q=x&after=", "q=x&after=demo-1",
		"q=x&after=AAAAAAAA-0000-4000-8000-000000000000",
	} {
		if got := request("GET", "/v1/issues/search?"+query, "", "", http.StatusBadRequest); !strings.Contains(got, `"code":"validation_failed"`) {
			t.Fatalf("invalid query response: %s", got)
		}
	}
	// Occupying the connection exercises the real request deadline.
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if got := request("GET", "/v1/issues/search?q=sharedterm", "", "", http.StatusGatewayTimeout); !strings.Contains(got, `"code":"search_timeout"`) || strings.Contains(got, "matches") {
		t.Fatalf("timed-out page: %s", got)
	}
}
