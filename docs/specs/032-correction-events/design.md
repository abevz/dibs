# Design

The coordinator checks the issue and target in an immediate transaction,
appends a `correction_recorded` event, and records the operation outcome
when the caller supplies an operation ID. The event payload holds the
target kind and ID, reason, body, and invocation mode. Existing event
storage and ordered streams carry it without a migration. A correction
affects audit presentation and leaves issue state, leases, and the original
records unchanged.

`POST /v1/issues/{issue_id}/corrections` returns the created event.
The CLI exposes `issue correct`, and MCP exposes `record_correction`
through the existing client. The target kind separates note and event IDs.
Missing targets return `not_found`, foreign or global targets return
`validation_failed`, and changed replays return `idempotency_conflict`.

Issue note and event history project direct corrections as `superseded` and
`superseded_by`. Entries and corrections remain in sequence order where the
event sequence applies. A chain annotates each directly targeted event.
CLI history retains the original body or payload and adds a supersession
marker and correction details. Model-facing text is delimited, with the
original field values available in structured output. Watch labels the
correction by target kind without displaying its free-form text.
