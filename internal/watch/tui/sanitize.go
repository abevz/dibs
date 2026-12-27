package tui

import (
	"strings"
	"unicode/utf8"

	"github.com/abevz/dibs/internal/core"
)

// displayRune also recognizes C1 controls sent as single bytes.
func displayRune(text string) (rune, int) {
	r, size := utf8.DecodeRuneInString(text)
	if r == utf8.RuneError && size == 1 && text[0] >= 0x80 && text[0] <= 0x9f {
		return rune(text[0]), 1
	}
	return r, size
}

func bidiControl(r rune) bool {
	return r == 0x061c || r == 0x200e || r == 0x200f ||
		r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}

func sanitizeDisplayText(text string, multiline bool) string {
	var out strings.Builder
	for len(text) > 0 {
		r, size := displayRune(text)
		text = text[size:]
		switch {
		case r == '\x1b':
			text = skipEscape(text)
		case r == 0x9b:
			text = skipSequence(text, 0x40, 0x7e)
		case r == 0x90 || r == 0x98 || r == 0x9d || r == 0x9e || r == 0x9f:
			text = skipControlString(text, r == 0x9d)
		case bidiControl(r):
		case r == '\r':
			text = strings.TrimPrefix(text, "\n")
			if multiline {
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}
		case r == '\n' && multiline:
			out.WriteByte('\n')
		case r < 0x20 || r >= 0x7f && r <= 0x9f:
			if !multiline {
				out.WriteByte(' ')
			}
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

func skipEscape(text string) string {
	if text == "" {
		return ""
	}
	switch text[0] {
	case '[':
		return skipSequence(text[1:], 0x40, 0x7e)
	case ']', 'P', 'X', '^', '_':
		return skipControlString(text[1:], text[0] == ']')
	default:
		return skipSequence(text, 0x30, 0x7e)
	}
}

// An incomplete sequence consumes its tail. Nested escapes are consumed as
// part of that tail, so their introducers cannot be mistaken for final bytes.
func skipSequence(text string, low, high rune) string {
	for len(text) > 0 {
		r, size := displayRune(text)
		text = text[size:]
		if r == '\x1b' || r == 0x9b || r == 0x90 || r == 0x98 || r == 0x9d || r == 0x9e || r == 0x9f {
			// A malformed prefix interrupted by a second control sequence is
			// ambiguous. Discard its remaining tail.
			return ""
		}
		if r >= low && r <= high {
			return text
		}
	}
	return ""
}

func skipControlString(text string, osc bool) string {
	for len(text) > 0 {
		r, size := displayRune(text)
		text = text[size:]
		if r == 0x9c || osc && r == '\a' {
			return text
		}
		if r == '\x1b' && strings.HasPrefix(text, "\\") {
			return text[1:]
		}
	}
	return ""
}

func singleLine(text string) string { return sanitizeDisplayText(text, false) }
func multiline(text string) string  { return sanitizeDisplayText(text, true) }

func sanitizeIssue(issue core.Issue) core.Issue {
	issue.ShortID = singleLine(issue.ShortID)
	issue.Title = singleLine(issue.Title)
	issue.IssueType = singleLine(issue.IssueType)
	issue.Status = singleLine(issue.Status)
	issue.Assignee = singleLine(issue.Assignee)
	issue.Holder = singleLine(issue.Holder)
	issue.LeaseHost = singleLine(issue.LeaseHost)
	issue.LeaseExpiresAt = singleLine(issue.LeaseExpiresAt)
	issue.CreatedAt = singleLine(issue.CreatedAt)
	issue.UpdatedAt = singleLine(issue.UpdatedAt)
	issue.ClosedAt = singleLine(issue.ClosedAt)
	issue.Description = multiline(issue.Description)
	issue.AcceptanceCriteria = multiline(issue.AcceptanceCriteria)
	issue.Tags = append([]string(nil), issue.Tags...)
	for i, tag := range issue.Tags {
		issue.Tags[i] = singleLine(tag)
	}
	issue.Dependencies = append([]core.Dependency(nil), issue.Dependencies...)
	for i := range issue.Dependencies {
		dep := &issue.Dependencies[i]
		dep.IssueShortID = singleLine(dep.IssueShortID)
		dep.DependsOnShortID = singleLine(dep.DependsOnShortID)
		dep.Kind = singleLine(dep.Kind)
	}
	if issue.DispatchBlock != nil {
		block := *issue.DispatchBlock
		block.Summary = singleLine(block.Summary)
		issue.DispatchBlock = &block
	}
	if issue.LastHandoff != nil {
		note := *issue.LastHandoff
		note.Author = singleLine(note.Author)
		note.Body = multiline(note.Body)
		note.Reason = singleLine(note.Reason)
		note.AttemptID = singleLine(note.AttemptID)
		note.CreatedAt = singleLine(note.CreatedAt)
		if note.GitContext != nil {
			git := *note.GitContext
			git.Worktree = singleLine(git.Worktree)
			git.Branch = singleLine(git.Branch)
			git.Head = singleLine(git.Head)
			note.GitContext = &git
		}
		issue.LastHandoff = &note
	}
	return issue
}

func sanitizeEvidence(item core.Evidence) core.Evidence {
	item.Kind = singleLine(item.Kind)
	item.Status = singleLine(item.Status)
	item.Path = singleLine(item.Path)
	item.SourcePath = singleLine(item.SourcePath)
	item.SHA256 = singleLine(item.SHA256)
	item.CommitSHA = singleLine(item.CommitSHA)
	item.DiffHash = singleLine(item.DiffHash)
	item.CreatedAt = singleLine(item.CreatedAt)
	item.PrunedAt = singleLine(item.PrunedAt)
	return item
}

func sanitizeDiscussion(d core.Discussion) core.Discussion {
	d.Issue = sanitizeIssue(d.Issue)
	d.Moderator = singleLine(d.Moderator)
	d.ModeratorKind = singleLine(d.ModeratorKind)
	d.Phase = singleLine(d.Phase)
	d.Round1RevealedAt = singleLine(d.Round1RevealedAt)
	d.CreatedAt = singleLine(d.CreatedAt)
	d.UpdatedAt = singleLine(d.UpdatedAt)
	d.Participants = append([]string(nil), d.Participants...)
	for i, participant := range d.Participants {
		d.Participants[i] = singleLine(participant)
	}
	d.SubmittedParticipants, d.PendingParticipants = nil, nil
	d.Budget.TokenEstimateMethod = singleLine(d.Budget.TokenEstimateMethod)
	if d.Blind || !d.Revealed {
		d.Blind, d.Revealed = true, false
		d.Notes = nil
		round := core.RoundBudget{Round: 1, NotesCount: d.SubmittedCount}
		for _, supplied := range d.Budget.Rounds {
			if supplied.Round == 1 {
				round.NotesCount = supplied.NotesCount
				break
			}
		}
		d.Budget = core.DiscussionBudget{
			TokenEstimateMethod: d.Budget.TokenEstimateMethod,
			BriefBytes:          d.Budget.BriefBytes, BriefEstTokens: d.Budget.BriefEstTokens,
			Rounds: []core.RoundBudget{round},
		}
		return d
	}
	d.Notes = append([]core.DiscussionNote(nil), d.Notes...)
	for i := range d.Notes {
		note := &d.Notes[i]
		note.Kind = singleLine(note.Kind)
		note.Author = singleLine(note.Author)
		note.CreatedAt = singleLine(note.CreatedAt)
		note.Body = multiline(note.Body)
	}
	d.Budget.Rounds = append([]core.RoundBudget(nil), d.Budget.Rounds...)
	for i := range d.Budget.Rounds {
		round := &d.Budget.Rounds[i]
		round.Kind = singleLine(round.Kind)
		round.ByParticipant = append([]core.ParticipantBudget(nil), round.ByParticipant...)
		for j := range round.ByParticipant {
			participant := &round.ByParticipant[j]
			participant.Participant = singleLine(participant.Participant)
		}
	}
	return d
}
