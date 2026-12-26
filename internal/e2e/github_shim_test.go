package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// GitHubComments reads the same per-test offline state as issue publish.
func (h *Harness) GitHubComments(repo string, number int) []GitHubComment {
	h.t.Helper()
	endpoint := fmt.Sprintf("repos/%s/issues/%d/comments", repo, number)
	ctx, cancel := context.WithTimeout(h.t.Context(), timeout)
	defer cancel()
	cmd := h.command(ctx, "gh", "api", endpoint, "--paginate", "--slurp")
	out, err := cmd.Output()
	if err != nil {
		h.t.Fatal(err)
	}
	var pages [][]GitHubComment
	if err := json.Unmarshal(out, &pages); err != nil {
		h.t.Fatal(err)
	}
	var comments []GitHubComment
	for _, page := range pages {
		comments = append(comments, page...)
	}
	return comments
}

type GitHubComment struct {
	ID        int
	Body      string
	URL       string `json:"html_url"`
	CreatedAt string `json:"created_at"`
}

// Exercise the fixture independently of any client deduplication policy.
func TestConcurrentCommentPosts(t *testing.T) {
	t.Parallel()
	h := NewHarness(t)
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	errs := make(chan error, 2)
	for _, body := range []string{"first", "second"} {
		go func() {
			cmd := h.command(ctx, "gh", "api", "repos/demo/example/issues/42/comments", "--method", "POST", "--input", "-")
			cmd.Stdin = strings.NewReader(fmt.Sprintf(`{"body":%q}`, body))
			errs <- cmd.Run()
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	comments := h.GitHubComments("demo/example", 42)
	if len(comments) != 2 || comments[0].ID == comments[1].ID || comments[0].Body == comments[1].Body ||
		comments[0].CreatedAt == "" || comments[0].CreatedAt != comments[1].CreatedAt {
		t.Fatalf("want two distinct same-second comments, got %+v", comments)
	}
}
