# Review

The owner request for afc-173 names issue discussion and PR comments.
This packet covers those reads. No additional public posting behavior
was requested. Opt-in import and a separate read command preserve
existing command behavior.

Checked against baseline `2d897a2` before implementation. CLI and MCP
share `ghsync.Import`. The current paginated reader returns bodies and
permalinks for marker detection. It needs more fields for review context.
`issue get --full` already displays the stored description.

Implementation and verification pending.
