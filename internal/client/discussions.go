package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/abevz/dibs/internal/core"
)

const discussionPath = "/v1/discussions"

func (c *Client) CreateDiscussion(ctx context.Context, req core.CreateDiscussionRequest) (core.Discussion, error) {
	var result core.Discussion
	err := c.doJSON(ctx, http.MethodPost, discussionPath, req, &result)
	return result, err
}

func (c *Client) GetDiscussion(ctx context.Context, issueID, viewer string) (core.Discussion, error) {
	var result core.Discussion
	err := c.doJSON(ctx, http.MethodGet, discussionReadPath(issueID, "", viewer), nil, &result)
	return result, err
}

func (c *Client) ReadDiscussionRound(ctx context.Context, issueID, round, viewer string) (core.DiscussionRound, error) {
	var result core.DiscussionRound
	path := discussionReadPath(issueID, "/rounds/"+url.PathEscape(round), viewer)
	err := c.doJSON(ctx, http.MethodGet, path, nil, &result)
	return result, err
}

func discussionReadPath(issueID, suffix, viewer string) string {
	path := discussionPath + "/" + url.PathEscape(issueID) + suffix
	if viewer != "" {
		path += "?" + url.Values{"viewer": {viewer}}.Encode()
	}
	return path
}

func (c *Client) PostDiscussionNote(ctx context.Context, issueID string, req core.PostDiscussionNoteRequest) (core.DiscussionMutation, error) {
	return c.mutateDiscussion(ctx, issueID, "notes", req)
}

func (c *Client) AdvanceDiscussionRound(ctx context.Context, issueID string, req core.AdvanceDiscussionRoundRequest) (core.DiscussionMutation, error) {
	return c.mutateDiscussion(ctx, issueID, "advance", req)
}

func (c *Client) SynthesizeDiscussion(ctx context.Context, issueID string, req core.SynthesizeDiscussionRequest) (core.DiscussionMutation, error) {
	return c.mutateDiscussion(ctx, issueID, "synthesis", req)
}

func (c *Client) CloseDiscussion(ctx context.Context, issueID string, req core.CloseDiscussionRequest) (core.DiscussionMutation, error) {
	return c.mutateDiscussion(ctx, issueID, "close", req)
}

func (c *Client) mutateDiscussion(ctx context.Context, issueID, action string, req any) (core.DiscussionMutation, error) {
	var result core.DiscussionMutation
	path := discussionPath + "/" + url.PathEscape(issueID) + "/" + action
	err := c.doJSON(ctx, http.MethodPost, path, req, &result)
	return result, err
}
