package core

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	DiscussionIssueType = "discussion"

	DiscussionCollecting = "collecting"
	DiscussionSynthesis  = "synthesis"
	DiscussionClosed     = "closed"

	DiscussionPosition = "position"
	DiscussionCritique = "critique"

	DiscussionOwner = "owner"
	DiscussionAgent = "agent"

	MaxDiscussionBriefBytes = 32768
)

type CreateDiscussionRequest struct {
	Project      string   `json:"project"`
	Title        string   `json:"title"`
	Brief        string   `json:"brief"`
	Participants []string `json:"participants"`
	Moderator    string   `json:"moderator,omitempty"`
	MaxRounds    int      `json:"max_rounds,omitempty"`
	MaxNoteBytes int      `json:"max_note_bytes,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Actor        string   `json:"actor"`
	OperationID  string   `json:"operation_id,omitempty"`
}

type PostDiscussionNoteRequest struct {
	Round       int    `json:"round"`
	Author      string `json:"author"`
	Body        string `json:"body"`
	OperationID string `json:"operation_id,omitempty"`
}

type AdvanceDiscussionRoundRequest struct {
	Round       int    `json:"round"`
	Actor       string `json:"actor"`
	Reason      string `json:"reason"`
	OperationID string `json:"operation_id,omitempty"`
}

type SynthesizeDiscussionRequest struct {
	Actor         string                   `json:"actor"`
	Body          string                   `json:"body"`
	Disagreements []DiscussionDisagreement `json:"disagreements,omitempty"`
	Close         *bool                    `json:"close,omitempty"`
	Reason        string                   `json:"reason,omitempty"`
	OperationID   string                   `json:"operation_id,omitempty"`
}

type CloseDiscussionRequest struct {
	Actor       string `json:"actor"`
	Resolution  string `json:"resolution"`
	Reason      string `json:"reason,omitempty"`
	OperationID string `json:"operation_id,omitempty"`
}

type DiscussionDisagreement struct {
	Topic    string `json:"topic"`
	Kind     string `json:"kind"`
	Evidence string `json:"evidence,omitempty"`
	Summary  string `json:"summary"`
}

type Discussion struct {
	Issue            Issue    `json:"issue"`
	Participants     []string `json:"participants"`
	Moderator        string   `json:"moderator"`
	ModeratorKind    string   `json:"moderator_kind"`
	MaxRounds        int      `json:"max_rounds"`
	MaxNoteBytes     int      `json:"max_note_bytes"`
	Phase            string   `json:"phase"`
	CurrentRound     int      `json:"current_round"`
	Round1RevealedAt string   `json:"round1_revealed_at,omitempty"`
	SynthesisNoteID  string   `json:"synthesis_note_id,omitempty"`
	CreatedAt        string   `json:"created_at"`
	UpdatedAt        string   `json:"updated_at"`
	DiscussionRead
	SubmittedParticipants *[]string `json:"submitted_participants,omitempty"`
	PendingParticipants   *[]string `json:"pending_participants,omitempty"`
}

type DiscussionRead struct {
	Blind             bool             `json:"blind"`
	Revealed          bool             `json:"revealed"`
	YourSubmitted     bool             `json:"your_submitted"`
	SubmittedCount    int              `json:"submitted_count"`
	TotalParticipants int              `json:"total_participants"`
	Notes             []DiscussionNote `json:"notes"`
	Budget            DiscussionBudget `json:"budget"`
}

type DiscussionRound struct {
	IssueID string `json:"issue_id"`
	Round   int    `json:"round"`
	Kind    string `json:"kind"`
	DiscussionRead
}

type DiscussionNote struct {
	ID        string `json:"id"`
	IssueID   string `json:"issue_id"`
	Kind      string `json:"kind"`
	Round     int    `json:"round"`
	Author    string `json:"author"`
	Body      string `json:"body,omitempty"`
	ByteLen   int    `json:"byte_len"`
	EstTokens int    `json:"est_tokens"`
	CreatedAt string `json:"created_at"`
}

type DiscussionMutation struct {
	IssueID       string                   `json:"issue_id"`
	Phase         string                   `json:"phase"`
	CurrentRound  int                      `json:"current_round"`
	Revealed      bool                     `json:"revealed"`
	Status        string                   `json:"status"`
	Note          *DiscussionNote          `json:"note,omitempty"`
	Budget        *DiscussionBudget        `json:"budget,omitempty"`
	Disagreements []DiscussionDisagreement `json:"disagreements,omitempty"`
}

type DiscussionBudget struct {
	TokenEstimateMethod       string        `json:"token_estimate_method"`
	BriefBytes                int           `json:"brief_bytes"`
	BriefEstTokens            int           `json:"brief_est_tokens"`
	Rounds                    []RoundBudget `json:"rounds"`
	SynthesisBytes            int           `json:"synthesis_bytes"`
	SynthesisEstTokens        int           `json:"synthesis_est_tokens"`
	TotalWrittenBytes         int           `json:"total_written_bytes"`
	TotalWrittenEstTokens     int           `json:"total_written_est_tokens"`
	EstCumulativeInputTokens  int           `json:"est_cumulative_input_tokens"`
	EstCumulativeOutputTokens int           `json:"est_cumulative_output_tokens"`
}

type RoundBudget struct {
	Round         int                 `json:"round"`
	Kind          string              `json:"kind,omitempty"`
	Revealed      bool                `json:"revealed"`
	NotesCount    int                 `json:"notes_count"`
	TotalBytes    *int                `json:"total_bytes,omitempty"`
	EstTokens     *int                `json:"est_tokens,omitempty"`
	ByParticipant []ParticipantBudget `json:"by_participant,omitempty"`
}

type ParticipantBudget struct {
	Participant string `json:"participant"`
	Bytes       int    `json:"bytes"`
	EstTokens   int    `json:"est_tokens"`
}

var discussionSlug = regexp.MustCompile(`^[a-z0-9._-]{1,64}$`)

func NormalizeDiscussionName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func NormalizeCreateDiscussion(req CreateDiscussionRequest) (CreateDiscussionRequest, error) {
	if strings.TrimSpace(req.Project) == "" || strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Actor) == "" {
		return req, NewAPIError(ErrValidationFailed, "project, title and actor are required")
	}
	if err := ValidateDiscussionText(req.Brief, MaxDiscussionBriefBytes, "brief"); err != nil {
		return req, err
	}
	if len(req.Participants) < 2 || len(req.Participants) > 8 {
		return req, NewAPIError(ErrValidationFailed, "participants must contain 2 to 8 names")
	}
	participants := make([]string, len(req.Participants))
	seen := make(map[string]bool, len(participants))
	for i, name := range req.Participants {
		name = NormalizeDiscussionName(name)
		if !discussionSlug.MatchString(name) || name == DiscussionOwner {
			return req, NewAPIError(ErrValidationFailed, "invalid or reserved participant name")
		}
		if seen[name] {
			return req, NewAPIError(ErrValidationFailed, "participant names must be unique")
		}
		seen[name] = true
		participants[i] = name
	}
	req.Participants = participants

	req.Moderator = NormalizeDiscussionName(req.Moderator)
	if req.Moderator == "" {
		req.Moderator = DiscussionOwner
	}
	if !discussionSlug.MatchString(req.Moderator) {
		return req, NewAPIError(ErrValidationFailed, "invalid moderator name")
	}
	if req.MaxRounds == 0 {
		req.MaxRounds = 2
	}
	if req.MaxRounds < 1 || req.MaxRounds > 3 {
		return req, NewAPIError(ErrValidationFailed, "max_rounds must be between 1 and 3")
	}
	if req.MaxNoteBytes == 0 {
		req.MaxNoteBytes = 8192
	}
	if req.MaxNoteBytes < 256 || req.MaxNoteBytes > 32768 {
		return req, NewAPIError(ErrValidationFailed, "max_note_bytes must be between 256 and 32768")
	}
	for _, tag := range req.Tags {
		if err := ValidateTag(tag); err != nil {
			return req, NewAPIError(ErrValidationFailed, err.Error())
		}
	}
	return req, nil
}

func ValidateDiscussionText(text string, limit int, field string) error {
	if strings.TrimSpace(text) == "" || !utf8.ValidString(text) {
		return NewAPIError(ErrValidationFailed, field+" must contain non-empty UTF-8 text")
	}
	if len(text) > limit {
		return NewAPIError(ErrValidationFailed, fmt.Sprintf("%s is %d bytes, limit is %d", field, len(text), limit))
	}
	return nil
}

func ValidateDiscussionDisagreements(disagreements []DiscussionDisagreement) error {
	for _, disagreement := range disagreements {
		switch disagreement.Kind {
		case "fact", "prediction", "value":
		default:
			return NewAPIError(ErrValidationFailed, "disagreement kind must be fact, prediction or value")
		}
	}
	return nil
}

func DiscussionSynthesisMaxBytes(maxNoteBytes int) int {
	return min(max(2*maxNoteBytes, 16384), 65536)
}

func EstimateTokens(text string) int {
	return (len(text) + 3) / 4
}
