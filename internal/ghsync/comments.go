package ghsync

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/abevz/dibs/internal/github"
)

type PRComments struct {
	Comments []github.Comment `json:"comments"`
}

func ListPRComments(ctx context.Context, gh github.Client, ref github.IssueRef) (PRComments, error) {
	endpoint := fmt.Sprintf("https://api.github.com/repos/%s/%s/pulls/%d/comments", ref.Owner, ref.Repo, ref.Number)
	comments, err := gh.ListComments(ctx, endpoint)
	if err != nil {
		return PRComments{}, err
	}
	if comments == nil {
		comments = []github.Comment{}
	}
	return PRComments{Comments: comments}, nil
}

// Keep control sequences out of both terminal output and stored snapshots.
// Structured review results retain the original GitHub fields.
func commentText(c github.Comment) string {
	author := c.User.Login
	if author == "" {
		author = "unknown"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "@%s", author)
	if c.CreatedAt != "" {
		fmt.Fprintf(&b, "  %s", c.CreatedAt)
	}
	if c.HTMLURL != "" {
		fmt.Fprintf(&b, "  %s", c.HTMLURL)
	}
	if c.ID != 0 && c.Path != "" {
		fmt.Fprintf(&b, "  (id %d)", c.ID)
	}
	if c.InReplyToID != 0 {
		fmt.Fprintf(&b, "  (reply to %d)", c.InReplyToID)
	}
	if c.Path != "" {
		fmt.Fprintf(&b, "\n%s", c.Path)
		switch {
		case c.Line != nil:
			fmt.Fprintf(&b, ":%d", *c.Line)
		case c.OriginalLine != nil:
			fmt.Fprintf(&b, " (original line %d)", *c.OriginalLine)
		}
		if c.Side != "" {
			fmt.Fprintf(&b, " %s", c.Side)
		}
	}
	b.WriteString("\n")
	b.WriteString(strings.ReplaceAll(c.Body, "\r\n", "\n"))
	return strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.Is(unicode.Bidi_Control, r) {
			return ' '
		}
		return r
	}, b.String())
}

func (r PRComments) Text() string {
	if len(r.Comments) == 0 {
		return "No pull request review comments."
	}
	var b strings.Builder
	for i, c := range r.Comments {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(commentText(c))
	}
	return b.String()
}

const snapshotLimit = 64 << 10

func discussionSnapshot(comments []github.Comment) string {
	if len(comments) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n## GitHub discussion (snapshot)")
	for i, c := range comments {
		entry := "\n\n" + commentText(c)
		// Reserve room for an omission notice if more comments follow.
		reserve := 0
		if i+1 < len(comments) {
			reserve = 64
		}
		if b.Len()+len(entry)+reserve > snapshotLimit {
			fmt.Fprintf(&b, "\n\n[Comments omitted: %d]", len(comments)-i)
			break
		}
		b.WriteString(entry)
	}
	return b.String()
}
