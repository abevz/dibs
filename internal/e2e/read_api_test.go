package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestBoardReadAPI(t *testing.T) {
	t.Parallel()
	h, short := seeded(t)
	id := h.issue(short).Issue.ID
	other := h.CreateIssue("demo", "Other issue")
	h.SeedProject("empty")
	for _, n := range []struct{ id, body string }{{short, "earlier"}, {short, "latest"}, {other, "unrelated"}} {
		h.RunCLI("issue", "note", "add", n.id, "--body", n.body).RequireSuccess(t)
	}
	hc := http.Client{Timeout: timeout, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", h.Socket)
	}}}
	defer hc.CloseIdleConnections()
	get := func(path string, status int, dst any) string {
		t.Helper()
		resp, err := hc.Get("http://dibs" + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status {
			t.Fatalf("%s: %d %s %v", path, resp.StatusCode, data, err)
		}
		if err := json.Unmarshal(data, dst); err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	type project struct {
		Key                string
		Ready, Total, Open int
		Created            int    `json:"created_7d"`
		Last               string `json:"last_event_at"`
	}
	var summary struct{ Projects []project }
	get("/v1/projects/summary", 200, &summary)
	if len(summary.Projects) != 2 || summary.Projects[0].Key != "demo" || summary.Projects[0].Ready != 2 || summary.Projects[0].Open != 2 || summary.Projects[0].Total != 2 || summary.Projects[0].Created != 2 || summary.Projects[0].Last == "" || summary.Projects[1] != (project{Key: "empty"}) {
		t.Fatalf("summary: %+v", summary)
	}
	var batch struct {
		Issues  []struct{ ID string }
		Notes   map[string][]struct{ Body string }
		Missing []string
	}
	body := get("/v1/issues/batch?id="+short+"&id="+id+"&id=demo-999&include_notes=true&note_limit=1", 200, &batch)
	if len(batch.Issues) != 1 || batch.Issues[0].ID != id || len(batch.Notes) != 1 || len(batch.Notes[id]) != 1 || batch.Notes[id][0].Body != "latest" || len(batch.Missing) != 1 || batch.Missing[0] != "demo-999" || strings.Contains(body, "unrelated") || strings.Contains(body, "earlier") {
		t.Fatalf("batch: %s", body)
	}
	var invalid struct{ Error struct{ Code string } }
	get("/v1/issues/batch?id="+short+"&note_limit=51", 400, &invalid)
	if invalid.Error.Code != "validation_failed" {
		t.Fatalf("unexpected error: %+v", invalid)
	}

	var statsCalls, summaryCalls atomic.Int32
	env := h.interceptReplies(func(resp *http.Response) error {
		switch resp.Request.URL.Path {
		case "/v1/stats":
			statsCalls.Add(1)
		case "/v1/projects/summary":
			summaryCalls.Add(1)
		}
		return nil
	})
	r := h.RunCLIWithEnv(env, "watch", "--once", "--json")
	r.RequireSuccess(t)
	var snapshot struct {
		Projects []project
		Ready    []json.RawMessage
	}
	if err := json.Unmarshal([]byte(r.Stdout), &snapshot); err != nil || len(snapshot.Ready) != 2 || len(snapshot.Projects) != 2 || snapshot.Projects[0] != summary.Projects[0] || snapshot.Projects[1] != summary.Projects[1] {
		t.Fatalf("watch: %s %v", r.Stdout, err)
	}
	if statsCalls.Load() != 0 || summaryCalls.Load() != 1 {
		t.Fatalf("watch requests: stats=%d summaries=%d", statsCalls.Load(), summaryCalls.Load())
	}
}
