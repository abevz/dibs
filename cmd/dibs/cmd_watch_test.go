package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/report"
	"github.com/abevz/dibs/internal/testsocket"
	"github.com/abevz/dibs/internal/watch"
)

func watchTestClient(t *testing.T) *client.Client {
	t.Helper()
	socket := testsocket.Path(t)
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("watch forwarded operator credentials")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			t.Errorf("watch issued write: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(405)
			return
		}
		var body any
		issue := core.Issue{ID: "i", ShortID: "demo-1", ProjectID: "p", Title: "Example issue", Status: "in_progress", Description: "Long description", UpdatedAt: "2026-10-01T10:00:00Z", Dependencies: []core.Dependency{{Kind: "related", DependsOnShortID: "demo-2"}}}
		switch r.URL.Path {
		case "/v1/projects":
			body = map[string]any{"projects": []core.Project{{ID: "p", Key: "demo"}}}
		case "/v1/issues":
			body = map[string]any{"issues": []core.Issue{issue}}
		case "/v1/issues/ready":
			body = map[string]any{"issues": []core.Issue{}}
		case "/v1/projects/summary":
			body = map[string]any{"projects": []core.ProjectSummary{{ProjectID: "p", Key: "demo", InProgress: 1, LastEventAt: "2026-10-01T10:00:00Z"}}}
		case "/v1/stats":
			body = map[string]any{"report": report.Report{ByProject: map[string]report.ProjectStats{"demo": {InProgress: 1, LastEventAt: "2026-10-01T10:00:00Z"}}}}
		case "/v1/events/recent", "/v1/events":
			body = core.EventPage{NextSince: "cursor"}
		case "/v1/issues/i":
			body = map[string]any{"issue": issue}
		case "/v1/issues/i/notes":
			body = map[string]any{"notes": []core.Note{{Body: "Last note", CreatedAt: "2026-10-01T10:00:00Z"}}}
		default:
			t.Errorf("unexpected GET: %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode(body)
	})
	server := httptest.NewUnstartedServer(handler)
	server.Listener.Close()
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	return client.New(socket)
}

func TestWatchOnceGoldenIncludesSummaryStaleAndSingleNewline(t *testing.T) {
	t.Setenv("DIBS_UNTRUSTED_DELIMITERS", "never")
	c := watchTestClient(t)
	oldJSON, oldStdout := jsonOutput, os.Stdout
	defer func() { jsonOutput, os.Stdout = oldJSON, oldStdout }()
	jsonOutput = false
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := runWatch(context.Background(), c, []string{"--once"})
	w.Close()
	out, err := io.ReadAll(r)
	r.Close()
	os.Stdout = oldStdout
	if runErr != nil || err != nil {
		t.Fatalf("run=%v read=%v", runErr, err)
	}
	for _, part := range []string{"PROJECT SUMMARY", "IN_PROGRESS", "STALE (1)", "demo-1", "since update"} {
		if !strings.Contains(string(out), part) {
			t.Fatalf("missing %q in %s", part, out)
		}
	}
	if !strings.HasSuffix(string(out), "\n") || strings.HasSuffix(string(out), "\n\n") {
		t.Fatalf("bad trailing newlines: %q", out)
	}
	block := readCLIDataBlock(t, string(out))
	if block.after != "\n" {
		t.Fatalf("unexpected text after the watch data block: %q", block.after)
	}
	// Only elapsed wall time varies; preserve every whitespace byte so the
	// golden catches terminal padding and extra trailing blank lines.
	normalized := regexp.MustCompile(`demo-1  \S+ since update`).ReplaceAllString(
		block.body, "demo-1  <age> since update",
	)
	want, err := os.ReadFile(filepath.Join("testdata", "watch-once.golden"))
	if err != nil {
		t.Fatal(err)
	}
	if normalized != string(want) {
		t.Fatalf("watch --once output mismatch\ngot:  %q\nwant: %q", normalized, want)
	}
}

func TestParseWatchInterval(t *testing.T) {
	tests := []struct {
		value   string
		want    time.Duration
		wantErr bool
	}{
		{value: "30s", want: 30 * time.Second},
		{value: "5m", want: 5 * time.Minute},
		{value: "2s", want: 2 * time.Second},
		{value: "1s", wantErr: true},
		{value: "0", wantErr: true},
		{value: "-1m", wantErr: true},
		{value: "soon", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			flags, err := watch.ParseFlags([]string{"--interval", tt.value})
			got := flags.Interval
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("watch --interval %q = %v,%v", tt.value, got, err)
			}
		})
	}
}

func TestWatchJSONPreservesSnapshot(t *testing.T) {
	t.Setenv("DIBS_UNTRUSTED_DELIMITERS", "always")
	oldJSON := jsonOutput
	defer func() { jsonOutput = oldJSON }()
	jsonOutput = true
	c := watchTestClient(t)
	data := captureCLIStream(t, &os.Stdout, func() {
		if err := runWatch(context.Background(), c, nil); err != nil {
			t.Fatal(err)
		}
	})
	var snapshot watch.Snapshot
	if err := json.Unmarshal([]byte(data), &snapshot); err != nil || len(snapshot.Stale) != 1 || snapshot.Stale[0].Issue.Title != "Example issue" {
		t.Fatalf("invalid snapshot: %s (%v)", data, err)
	}
}

func TestWatchSnapshotContracts(t *testing.T) {
	c := watchTestClient(t)
	now := time.Date(2026, 10, 1, 10, 15, 0, 0, time.UTC)
	oldJSON := jsonOutput
	t.Cleanup(func() { jsonOutput = oldJSON })
	for _, tc := range []struct {
		name, project string
		asJSON, wrap  bool
	}{
		{name: "watch-once-scoped", project: "demo", wrap: true},
		{name: "watch-once-human"},
		{name: "watch-json", asJSON: true, wrap: true},
		{name: "watch-json-scoped", project: "demo", asJSON: true, wrap: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := "never"
			if tc.wrap {
				policy = "always"
			}
			t.Setenv("DIBS_UNTRUSTED_DELIMITERS", policy)
			args := []string{"--once"}
			if tc.project != "" {
				args = append(args, "--project", tc.project)
			}
			jsonOutput = tc.asJSON
			var data string
			switch {
			case tc.asJSON:
				data = captureCLIStream(t, &os.Stdout, func() {
					if err := runWatch(context.Background(), c, args[1:]); err != nil {
						t.Fatal(err)
					}
				})
				// The CLI records wall time. Freeze just that field, leaving the
				// encoding and all other bytes under the golden comparison.
				data = regexp.MustCompile(`"updated_at":"[^"]+","catching_up_events":`).ReplaceAllString(data, `"updated_at":"`+now.Format(time.RFC3339)+`","catching_up_events":`)
			default:
				snapshot, err := watch.New(c, tc.project).Refresh(context.Background(), now)
				if err != nil {
					t.Fatal(err)
				}
				data = formatCLIRead(watch.RenderOnce(snapshot, now), true, func() bool { return false }) + "\n"
				if tc.wrap {
					readCLIDataBlock(t, data)
					data = regexp.MustCompile(`id="[0-9a-f]{32}"`).ReplaceAllString(data, `id="<id>"`)
				}
			}
			path := filepath.Join("testdata", tc.name+".golden")
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if data != string(want) {
				t.Fatalf("snapshot mismatch\ngot:  %q\nwant: %q", data, want)
			}
		})
	}
}

func TestWatchViewerFlagUnprivileged(t *testing.T) {
	t.Setenv("DIBS_OPERATOR_TOKEN", "test-token")
	t.Setenv("DIBS_ACTOR", "ignored")
	c := watchTestClient(t)
	for _, args := range [][]string{{"--as"}, {"--as", ""}, {"--as", "  "}, {"--as", "--interval"}} {
		err := validateCommandArgs(append([]string{"watch"}, args...))
		if err == nil || !strings.Contains(err.Error(), "--as requires a viewer name") {
			t.Errorf("args %q: expected missing viewer error, got %v", args, err)
		}
	}
	for _, args := range [][]string{{"--as"}, {"--as", ""}, {"--as", "  "}, {"--as", "--once"}, {"--as", "two words"}} {
		if err := runWatch(context.Background(), c, args); err == nil || !strings.Contains(err.Error(), "--as requires") {
			t.Errorf("args %q: expected viewer validation, got %v", args, err)
		}
	}
	help, ok := leafHelp([]string{"watch", "--help"})
	if !ok || !strings.Contains(help, "--as") || !strings.Contains(help, "DIBS_ACTOR then owner") {
		t.Fatalf("watch help is missing viewer precedence: %s", help)
	}
	out := captureCLIStream(t, &os.Stdout, func() {
		if err := runWatch(context.Background(), c, []string{"--as", "  Claude  ", "--once"}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "demo-1") {
		t.Fatalf("watch once output missing: %q", out)
	}
}

func TestFindWatchTUI(t *testing.T) {
	bin, other := t.TempDir(), t.TempDir()
	exe := filepath.Join(bin, "dibs")
	t.Setenv("PATH", other)
	if _, err := findWatchTUI(exe); err == nil || !strings.Contains(err.Error(), "dibs-tui") ||
		!strings.Contains(err.Error(), "dibs watch --once") || !strings.Contains(err.Error(), "dibs watch --json") {
		t.Fatalf("missing companion: %v", err)
	}
	for _, dir := range []string{other, bin} {
		want := filepath.Join(dir, "dibs-tui")
		if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		if got, err := findWatchTUI(exe); err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	}
}
