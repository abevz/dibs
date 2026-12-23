# Design

## Issue snapshot

At baseline `2d897a2`, CLI and MCP resolve the local target separately and
call `internal/ghsync.Import`. After the existing lookup, source checks
and actor resolution, fetch the canonical `comments_url` via
`github.Client.ListComments` only when requested. Append a labeled section
to the description before the single CreateIssue RPC. This keeps the
snapshot atomic even if two importers race. No new note, event type,
migration or daemon endpoint is needed. Read it with `issue get --full`
or the JSON issue result. Bound the added text to 64 KiB, keeping whole
comments from the beginning and reporting the omitted count. Preserve
each included body verbatim. Apply terminal control filtering only to
CLI text views of GitHub descriptions and PR feedback (packet 028).

## Pull request review

Validate the source locally. Reuse the reference grammar from 018 with
the URL segment `pull` instead of `issues`. Build the GitHub API path
`repos/{owner}/{repo}/pulls/{number}/comments` from validated fields.
Reuse the existing paginated gh reader, timeout and error classification.
This endpoint lists diff comments and replies. It excludes general PR
discussion and review summaries. Return an object with a `comments` array
(empty when there are no reviews). Preserve GitHub field names including
`user.login`, `path`, `line`, `original_line`, `side` and `in_reply_to_id`.
Text output identifies outdated locations separately. CLI reads need no
daemon. MCP registers the result as untrusted text.

See the GitHub REST contracts for
[issue comments](https://docs.github.com/en/rest/issues/comments)
and [review comments](https://docs.github.com/en/rest/pulls/comments).
