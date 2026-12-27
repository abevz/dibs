# Design

Keep the snapshot service and plain rendering in internal/watch. Only
cmd/dibs-tui imports the interactive model in internal/watch/tui. Validate
watch options before dispatch and replace the interactive CLI process so
its terminal and signal ownership transfer together. Use line prompts
for issue creation and require explicit confirmation before any write.

Keep the existing update asset names and member list for installed clients
that reject unknown archive members. Provide the full distribution to
the release installer and formula. Self-update of the companion is outside
this slice.
