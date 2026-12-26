package ghsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/github"
)

type PublishError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *PublishError) Error() string { return e.Code + ": " + e.Message }

// ExternalKeyError is a local publish preflight validation error. It keeps
// the CLI's existing human text while MCP reports validation_failed.
type ExternalKeyError struct{ Message string }

func (e *ExternalKeyError) Error() string { return e.Message }

type PublishResult struct {
	OK         bool          `json:"ok"`
	Already    bool          `json:"already"`
	CommentURL string        `json:"comment_url"`
	Error      *PublishError `json:"error"`
	ShortID    string        `json:"-"`
}

// Failure keeps the same code/message shape in CLI JSON and MCP tool errors.
func Failure(err error) PublishResult {
	code, message := "publish_failed", err.Error()
	var ghErr *github.Error
	var syncErr *PublishError
	var clientErr *client.ClientError
	switch {
	case errors.As(err, &ghErr):
		code, message = ghErr.Code, ghErr.Message()
	case errors.As(err, &syncErr):
		code, message = syncErr.Code, syncErr.Message
	case errors.As(err, &clientErr):
		code, message = clientErr.Code, clientErr.Message
	}
	return PublishResult{Error: &PublishError{Code: code, Message: message}}
}

func RequireGitHubExternalKey(ctx context.Context, c Coordinator, issueID string) error {
	issue, _, err := c.GetIssue(ctx, issueID)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(issue.ExternalKey, "github:") {
		return &ExternalKeyError{Message: fmt.Sprintf("issue %s has no GitHub external key; import or link a GitHub issue before --publish", issue.ShortID)}
	}
	_, err = github.ParseIssueRef(strings.TrimPrefix(issue.ExternalKey, "github:"))
	if err != nil {
		return &ExternalKeyError{Message: fmt.Sprintf("invalid GitHub external key: %v", err)}
	}
	return nil
}

func Publish(ctx context.Context, c Coordinator, gh github.Client, issueID string) (PublishResult, error) {
	return PublishWithLeaseToken(ctx, c, gh, issueID, "")
}

func PublishWithLeaseToken(ctx context.Context, c Coordinator, gh github.Client, issueID, leaseToken string) (PublishResult, error) {
	issue, _, err := c.GetIssue(ctx, issueID)
	if err != nil {
		return PublishResult{}, err
	}
	return PublishIssue(ctx, c, gh, issue, leaseToken)
}

// PublishCloseResult only creates a comment for the close that just succeeded.
// A replay after a newer close can recover an existing comment for the old ID.
func PublishCloseResult(ctx context.Context, c Coordinator, gh github.Client, issueID string, result core.CloseIssueResult, generation int64, leaseTokens ...string) (PublishResult, error) {
	issue, _, err := c.GetIssue(ctx, issueID)
	if err != nil {
		return PublishResult{}, err
	}
	events, err := c.ListEvents(ctx, issue.ID)
	if err != nil {
		return PublishResult{}, err
	}
	latest := true
	for i := len(events) - 1; i >= 0; i-- {
		event := events[i]
		if event.EventType == "issue_operator_closed" {
			latest = false
		}
		if event.EventType != "issue_closed" {
			continue
		}
		match, err := matchesClose(event, result, generation)
		if err != nil {
			return PublishResult{}, err
		}
		if !match {
			latest = false
			continue
		}
		if latest {
			closed, err := parseClose(event)
			if err != nil {
				return PublishResult{}, err
			}
			return publishSelectedClose(ctx, gh, issue, closed, leaseTokens)
		}
		if !strings.HasPrefix(issue.ExternalKey, "github:") {
			break
		}
		ref, err := github.ParseIssueRef(strings.TrimPrefix(issue.ExternalKey, "github:"))
		if err != nil {
			return PublishResult{}, err
		}
		source, err := gh.GetIssue(ctx, ref)
		if err != nil {
			return PublishResult{}, err
		}
		return findOrCreateComment(ctx, gh, issue.ID, source.CommentsURL, event.ID, nil)
	}
	return PublishResult{}, staleClose()
}

func staleClose() error {
	return &PublishError{Code: "stale_close", Message: "the requested close is no longer current"}
}

func matchesClose(event core.Event, result core.CloseIssueResult, generation int64) (bool, error) {
	if result.CloseEventID != "" {
		return event.ID == result.CloseEventID, nil
	}
	// Older daemons and previously recorded operation results lack an ID.
	if event.CreatedAt != result.ClosedAt || generation <= 0 {
		return false, nil
	}
	var payload struct {
		LeaseGeneration int64 `json:"lease_generation"`
	}
	if err := json.Unmarshal([]byte(event.PayloadJSON), &payload); err != nil {
		return false, fmt.Errorf("invalid close event: %w", err)
	}
	return payload.LeaseGeneration == generation, nil
}

func PublishIssue(ctx context.Context, c Coordinator, gh github.Client, issue core.Issue, leaseTokens ...string) (PublishResult, error) {
	return PublishIssueWithSummary(ctx, c, gh, issue, "", leaseTokens...)
}

func PublishIssueWithSummary(ctx context.Context, c Coordinator, gh github.Client, issue core.Issue, summary string, leaseTokens ...string) (PublishResult, error) {
	events, err := c.ListEvents(ctx, issue.ID)
	if err != nil {
		return PublishResult{}, err
	}
	closed, err := LatestClose(events)
	if err != nil {
		return PublishResult{}, err
	}
	if summary != "" {
		if closed.PublicSummary != "" && closed.PublicSummary != summary {
			return PublishResult{}, &PublishError{Code: "public_summary_conflict", Message: "this close already has a different public summary"}
		}
		closed.PublicSummary = summary
	}
	return publishSelectedClose(ctx, gh, issue, closed, leaseTokens)
}

func publishSource(ctx context.Context, gh github.Client, issue core.Issue) (github.Issue, error) {
	if issue.Status != "done" && issue.Status != "cancelled" {
		return github.Issue{}, fmt.Errorf("issue %s is not closed; close it before publishing", issue.ShortID)
	}
	if !strings.HasPrefix(issue.ExternalKey, "github:") {
		return github.Issue{}, fmt.Errorf("issue %s has no GitHub external key", issue.ShortID)
	}
	ref, err := github.ParseIssueRef(strings.TrimPrefix(issue.ExternalKey, "github:"))
	if err != nil {
		return github.Issue{}, fmt.Errorf("invalid GitHub external key: %w", err)
	}
	source, err := gh.GetIssue(ctx, ref)
	if err != nil {
		return github.Issue{}, err
	}
	if source.Locked {
		return github.Issue{}, &github.Error{Code: "locked", Remedy: "unlock the GitHub issue or ask a repository maintainer to do so"}
	}
	if source.IsPullRequest() {
		return github.Issue{}, fmt.Errorf("GitHub source is a pull request, not an issue")
	}
	return source, nil
}

func publishSelectedClose(ctx context.Context, gh github.Client, issue core.Issue, closed CloseRecord, leaseTokens []string) (PublishResult, error) {
	if closed.Event.ID == "" {
		return PublishResult{}, fmt.Errorf("close event has no ID")
	}
	if err := ValidatePublicText(closed, leaseTokens...); err != nil {
		return PublishResult{}, err
	}
	source, err := publishSource(ctx, gh, issue)
	if err != nil {
		return PublishResult{}, err
	}
	return findOrCreateComment(ctx, gh, issue.ID, source.CommentsURL, closed.Event.ID, &closed)
}

// A nil close permits marker lookup only, for a replay of a stale close.
func findOrCreateComment(ctx context.Context, gh github.Client, issueID, url, eventID string, closed *CloseRecord) (PublishResult, error) {
	lock, err := lockPublish(ctx, issueID)
	if err != nil {
		return PublishResult{}, fmt.Errorf("lock publication: %w", err)
	}
	defer lock.Close()
	marker := fmt.Sprintf("<!-- dibs:publish issue=%s close_event=%s -->", issueID, eventID)
	comments, err := gh.ListComments(ctx, url)
	if err != nil {
		return PublishResult{}, err
	}
	for _, comment := range comments {
		if strings.Contains(comment.Body, marker) {
			return PublishResult{OK: true, Already: true, CommentURL: comment.HTMLURL}, nil
		}
	}
	if closed == nil {
		return PublishResult{}, staleClose()
	}
	comment, err := gh.CreateComment(ctx, url, RenderPublishComment(*closed, marker))
	if err != nil {
		return PublishResult{}, err
	}
	return PublishResult{OK: true, CommentURL: comment.HTMLURL}, nil
}

var credentialPattern = regexp.MustCompile(
	`gh[pousr]_[A-Za-z0-9_]+|github_pat_[A-Za-z0-9_]+` +
		`|(?:\bsk-|sk-(?:proj|ant)-)[A-Za-z0-9_-]{6,}|(?:AKIA|ASIA)[A-Z0-9]{16}` +
		`|(?i:\bbearer\s+\S+)|-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----`)

func ValidatePublicText(closed CloseRecord, leaseTokens ...string) error {
	secrets := []string{os.Getenv("DIBS_LEASE_TOKEN"), os.Getenv("DIBS_OPERATOR_TOKEN"), os.Getenv("AF_OPERATOR_TOKEN")}
	secrets = append(secrets, leaseTokens...)
	for _, field := range []string{closed.PublicSummary, closed.Branch, closed.PRURL, closed.CommitSHA} {
		if credentialPattern.MatchString(field) {
			return &PublishError{Code: "secret_in_text", Message: "this close cannot be published: public text contains a possible credential"}
		}
		for _, secret := range secrets {
			if secret != "" && strings.Contains(field, secret) {
				return &PublishError{Code: "secret_in_text", Message: "this close cannot be published: public text contains a protected token"}
			}
		}
	}
	return nil
}

func RenderPublishComment(closed CloseRecord, marker string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**dibs:** closed as **%s**.\n", closed.Resolution)
	if closed.PRURL != "" || closed.CommitSHA != "" || closed.Branch != "" {
		b.WriteString("\n")
	}
	if closed.PRURL != "" {
		fmt.Fprintf(&b, "- PR: %s\n", closed.PRURL)
	}
	if closed.CommitSHA != "" {
		fmt.Fprintf(&b, "- Commit: `%s`", closed.CommitSHA)
		if closed.Branch != "" {
			fmt.Fprintf(&b, " on `%s`", closed.Branch)
		}
		b.WriteString("\n")
	} else if closed.Branch != "" {
		fmt.Fprintf(&b, "- Branch: `%s`\n", closed.Branch)
	}
	if summary := closed.PublicSummary; summary != "" {
		b.WriteString("\n")
		runes := []rune(summary)
		if len(runes) > 2000 {
			summary = string(runes[:1999]) + "…"
		}
		for _, line := range strings.Split(summary, "\n") {
			fmt.Fprintf(&b, "> %s\n", line)
		}
	}
	fmt.Fprintf(&b, "\n%s", marker)
	return b.String()
}
