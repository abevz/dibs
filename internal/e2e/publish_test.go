package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type publication struct {
	OK, Already bool
	URL         string `json:"comment_url"`
	Error       *struct{ Code string }
}

type publishedClose struct {
	EventID  string `json:"close_event_id"`
	ClosedAt string `json:"closed_at"`
	Publish  publication
}

func (h *Harness) closeForPublish(id string, env []string, extra ...string) publishedClose {
	h.t.Helper()
	args := []string{"--json", "issue", "close", id, "--resolution", "done", "--expected-version", "latest", "--note", "private incident details"}
	r := h.RunCLIWithEnv(env, append(args, extra...)...)
	r.RequireSuccess(h.t)
	var result publishedClose
	if err := json.Unmarshal([]byte(r.Stdout), &result); err != nil || result.EventID == "" || result.ClosedAt == "" {
		h.t.Fatalf("invalid close result: %s (%v)", r.Stdout, err)
	}
	return result
}

func TestPublishPublicSummary(t *testing.T) {
	for _, at := range []string{"none", "close", "publish"} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()
			h, id := seeded(t, "--external-key", "github:demo/example#42")
			closeArgs := []string{"--branch", "fix/login", "--pr-url", "https://github.com/demo/example/pull/9", "--commit-sha", "abc123"}
			publishArgs := []string{"issue", "publish", id}
			if at == "close" {
				closeArgs = append(closeArgs, "--public-summary", "Login restored")
			}
			if at == "publish" {
				publishArgs = append(publishArgs, "--public-summary", "Login restored")
			}
			closed := h.closeForPublish(id, h.claim(id), closeArgs...)
			var result publication
			h.RunCLIJSON(&result, publishArgs...)
			comments := h.GitHubComments("demo/example", 42)
			if !result.OK || result.Already || len(comments) != 1 {
				t.Fatalf("publish=%+v comments=%+v", result, comments)
			}
			v := h.requireDone(id)
			if len(v.Notes) != 1 || v.Notes[0].Body != "private incident details" {
				t.Fatal("local closing note lost")
			}
			want := "**dibs:** closed as **done**.\n\n- PR: https://github.com/demo/example/pull/9\n- Commit: `abc123` on `fix/login`\n"
			if at != "none" {
				want += "\n> Login restored\n"
			}
			want += "\n<!-- dibs:publish issue=" + v.Issue.ID + " close_event=" + closed.EventID + " -->"
			if comments[0].Body != want {
				t.Fatalf("unexpected public body %q, want %q", comments[0].Body, want)
			}
		})
	}
}

func TestPublishRejectsSecrets(t *testing.T) {
	for _, tc := range []struct{ flag, value string }{
		{"--public-summary", "Bearer example-secret"},
		{"--branch", "fix/ghp_exampleSecret123"},
		{"--pr-url", "https://github.com/demo/example/pull/1?auth=operator-secret"},
		{"--commit-sha", "AKIAIOSFODNN7EXAMPLE"},
		{"at-publish", "sk-ant-example-secret"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			t.Parallel()
			h, id := seeded(t, "--external-key", "github:demo/example#42")
			args := []string{"--json", "issue", "publish", id}
			if tc.flag == "at-publish" {
				h.closeForPublish(id, h.claim(id))
				args = append(args, "--public-summary", tc.value)
			} else {
				h.closeForPublish(id, h.claim(id), tc.flag, tc.value)
			}
			r := h.RunCLIWithEnv([]string{"DIBS_OPERATOR_TOKEN=operator-secret"}, args...)
			var result publication
			if err := json.Unmarshal([]byte(r.Stdout), &result); err != nil || r.Code == 0 || result.OK || result.Error == nil ||
				result.Error.Code != "secret_in_text" || strings.Contains(r.Stdout+r.Stderr, tc.value) || len(h.GitHubComments("demo/example", 42)) != 0 {
				t.Fatalf("secret guard: %+v (%v)", r, err)
			}
		})
	}
}

func TestPublishSameSecondReplay(t *testing.T) {
	const operator = "DIBS_OPERATOR_TOKEN=offline-operator"
	h := NewHarness(t)
	h.StartDaemon(operator)
	h.SeedProject("demo")
	id := h.CreateIssue("demo", "Replay", "--external-key", "github:demo/example#42")
	firstEnv := h.claim(id)
	firstArgs := []string{"--public-summary", "old result", "--operation-id", "publish-close-0001"}
	// Start at a second boundary so both real daemon close timestamps collide.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	first := h.closeForPublish(id, firstEnv, firstArgs...)
	h.RunCLIWithEnv([]string{operator}, "issue", "operator-reopen", id, "--reason", "more work").RequireSuccess(t)
	path := filepath.Join(h.Dir, "second.lease")
	h.RunCLI("issue", "claim", id, "--token-file", path).RequireSuccess(t)
	h.RunCLI("issue", "note", "add", id, "--body", "private progress").RequireSuccess(t)
	second := h.closeForPublish(id, []string{"DIBS_LEASE_TOKEN_FILE=" + path}, "--public-summary", "current result")
	if first.EventID == second.EventID || first.ClosedAt != second.ClosedAt {
		t.Fatalf("expected two distinct closes in the same second: %+v / %+v", first, second)
	}
	replay := h.closeForPublish(id, firstEnv, append(firstArgs, "--publish")...)
	if replay.EventID != first.EventID || replay.Publish.Error == nil || replay.Publish.Error.Code != "stale_close" ||
		len(h.GitHubComments("demo/example", 42)) != 0 {
		t.Fatalf("stale replay: %+v", replay)
	}
	var result publication
	h.RunCLIJSON(&result, "issue", "publish", id)
	comments := h.GitHubComments("demo/example", 42)
	if !result.OK || len(comments) != 1 || !strings.Contains(comments[0].Body, "close_event="+second.EventID+" -->") ||
		!strings.Contains(comments[0].Body, "> current result") || strings.Contains(comments[0].Body, "old result") ||
		strings.Contains(comments[0].Body, "private") {
		t.Fatalf("wrong close published: %+v", comments)
	}
}

func TestConcurrentPublish(t *testing.T) {
	t.Parallel()
	h, id := seeded(t, "--external-key", "github:demo/example#42")
	h.closeForPublish(id, h.claim(id))
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	var commands [2]*exec.Cmd
	var outputs [2]bytes.Buffer
	for i := range commands {
		cmd := h.command(ctx, "dibs", "--json", "issue", "publish", id)
		cmd.Stdout = &outputs[i]
		commands[i] = cmd
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
	}
	var results [2]publication
	for i, cmd := range commands {
		if err := cmd.Wait(); err != nil {
			t.Errorf("publish %d: %v, %s", i, err, outputs[i].String())
		}
		if err := json.Unmarshal(outputs[i].Bytes(), &results[i]); err != nil {
			t.Error(err)
		}
	}
	comments := h.GitHubComments("demo/example", 42)
	if len(comments) != 1 || !results[0].OK || !results[1].OK || results[0].Already == results[1].Already ||
		results[0].URL != comments[0].URL || results[1].URL != comments[0].URL {
		t.Fatalf("results=%+v comments=%+v", results, comments)
	}
}

func TestPublishAfterCloseAndRun(t *testing.T) {
	for _, command := range []string{"close", "run"} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			h, id := seeded(t, "--external-key", "github:demo/example#42")
			var closed publishedClose
			if command == "close" {
				closed = h.closeForPublish(id, h.claim(id), "--publish", "--public-summary", "safe summary")
			} else {
				h.RunCLIJSON(&closed, "issue", "run", id, "--note", "private run details", "--publish", "--", "true")
			}
			comments := h.GitHubComments("demo/example", 42)
			if !closed.Publish.OK || closed.EventID == "" || len(comments) != 1 ||
				!strings.Contains(comments[0].Body, "close_event="+closed.EventID+" -->") ||
				strings.Contains(comments[0].Body, "private") || strings.Contains(comments[0].Body, "> safe summary") != (command == "close") {
				t.Fatalf("close=%+v comments=%+v", closed, comments)
			}
		})
	}
}
