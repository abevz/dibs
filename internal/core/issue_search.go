package core

import (
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	IssueSearchMaxBytes = 256
	IssueSearchMaxPage  = 200
)

type IssueSearchParams struct {
	Query string
	Limit int
	After string
}

type IssueMatchField string

const (
	IssueMatchID       IssueMatchField = "id"
	IssueMatchTitle    IssueMatchField = "title"
	IssueMatchAssignee IssueMatchField = "assignee"
	IssueMatchHolder   IssueMatchField = "holder"
	IssueMatchTag      IssueMatchField = "tag"
	IssueMatchDesc     IssueMatchField = "desc"
	IssueMatchAC       IssueMatchField = "ac"
	IssueMatchNote     IssueMatchField = "note"
)

type IssueSearchMatch struct {
	IssueID       string            `json:"issue_id"`
	MatchedFields []IssueMatchField `json:"matched_fields"`
}

type IssueSearchPage struct {
	Matches    []IssueSearchMatch `json:"matches"`
	NextCursor string             `json:"next_cursor,omitempty"`
}

func NormalizeIssueSearchQuery(query string) (string, error) {
	if !utf8.ValidString(query) {
		return "", NewAPIError(ErrValidationFailed, "search query must be valid UTF-8")
	}
	query = strings.TrimSpace(query)
	if len(query) == 0 || len(query) > IssueSearchMaxBytes {
		return "", NewAPIError(ErrValidationFailed, "search query must be 1–256 bytes after trimming")
	}
	return query, nil
}

func (p IssueSearchParams) Normalize() (IssueSearchParams, error) {
	query, err := NormalizeIssueSearchQuery(p.Query)
	if err != nil {
		return IssueSearchParams{}, err
	}
	p.Query = query
	if p.Limit == 0 {
		p.Limit = IssueSearchMaxPage
	}
	if p.Limit < 1 || p.Limit > IssueSearchMaxPage {
		return IssueSearchParams{}, NewAPIError(ErrValidationFailed, "limit must be an integer from 1 to 200")
	}
	if p.After != "" {
		id, err := uuid.Parse(p.After)
		if err != nil || id.String() != p.After {
			return IssueSearchParams{}, NewAPIError(ErrValidationFailed, "after must be a canonical UUID")
		}
	}
	return p, nil
}
