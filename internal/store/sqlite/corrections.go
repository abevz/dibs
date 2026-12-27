package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/abevz/dibs/internal/core"
	"github.com/google/uuid"
)

const operationKindCorrection = "record_correction"

func RecordCorrection(ctx context.Context, db *sql.DB, issueID string, req core.CreateCorrectionRequest) (_ core.Event, retErr error) {
	defer classifyError(&retErr)
	if err := core.ValidateCreateCorrection(req); err != nil {
		return core.Event{}, core.NewAPIError(core.ErrValidationFailed, err.Error())
	}
	for attempt := 0; attempt < 2; attempt++ {
		event, err := recordCorrectionAttempt(ctx, db, issueID, req)
		if !errors.Is(err, errOperationRace) {
			return event, err
		}
	}
	return core.Event{}, core.NewAPIError(core.ErrConflict, "correction raced a concurrent operation; retry")
}

func recordCorrectionAttempt(ctx context.Context, db *sql.DB, issueID string, req core.CreateCorrectionRequest) (core.Event, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return core.Event{}, fmt.Errorf("begin correction: %w", err)
	}
	defer tx.Rollback()

	operationID := req.OperationID
	req.OperationID = ""
	fingerprint := requestFingerprint(req)
	if event, found, err := replayOperation[core.Event](ctx, tx, operationID, operationKindCorrection, issueID, fingerprint); found || err != nil {
		return event, err
	}
	if _, err := readTerminalIssue(ctx, tx, issueID); err != nil {
		return core.Event{}, err
	}

	query := `SELECT issue_id FROM notes WHERE id = ?`
	if req.TargetKind == core.CorrectionTargetEvent {
		query = `SELECT issue_id FROM events WHERE id = ?`
	}
	var targetIssue sql.NullString
	err = tx.QueryRowContext(ctx, query, req.TargetID).Scan(&targetIssue)
	if err == sql.ErrNoRows {
		return core.Event{}, core.NewAPIError(core.ErrNotFound, "target "+req.TargetKind+" not found")
	}
	if err != nil {
		return core.Event{}, fmt.Errorf("read correction target: %w", err)
	}
	if !targetIssue.Valid || targetIssue.String != issueID {
		return core.Event{}, core.NewAPIError(core.ErrValidationFailed, "target "+req.TargetKind+" belongs to a different issue")
	}

	mode, _ := core.NormalizeInvocationMode(req.InvocationMode) // Validated before opening the transaction.
	payload, err := json.Marshal(core.CorrectionPayload{
		TargetKind: req.TargetKind, TargetID: req.TargetID, Reason: req.Reason, Body: req.Body, InvocationMode: mode,
	})
	if err != nil {
		return core.Event{}, fmt.Errorf("encode correction: %w", err)
	}
	now := time.Now().UTC()
	event := core.Event{
		ID: uuid.NewString(), IssueID: issueID, Actor: req.Actor, EventType: core.EventTypeCorrectionRecorded,
		PayloadJSON: string(payload), CreatedAt: now.Format(time.RFC3339),
	}
	err = tx.QueryRowContext(ctx, `
		INSERT INTO events (id, issue_id, actor, event_type, payload_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?) RETURNING sequence`,
		event.ID, event.IssueID, event.Actor, event.EventType, event.PayloadJSON, event.CreatedAt,
	).Scan(&event.Sequence)
	if err != nil {
		return core.Event{}, fmt.Errorf("insert correction: %w", err)
	}
	if operationID != "" {
		if err := recordOperation(ctx, tx, operationID, operationKindCorrection, issueID, req.Actor, fingerprint, event, now); err != nil {
			return core.Event{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return core.Event{}, fmt.Errorf("commit correction: %w", err)
	}
	return event, nil
}

func decodeCorrection(event core.Event) (core.Correction, error) {
	var payload core.CorrectionPayload
	if err := json.Unmarshal([]byte(event.PayloadJSON), &payload); err != nil {
		return core.Correction{}, fmt.Errorf("decode correction %s: %w", event.ID, err)
	}
	return core.Correction{
		EventID: event.ID, Sequence: event.Sequence, TargetKind: payload.TargetKind, TargetID: payload.TargetID,
		Actor: event.Actor, Reason: payload.Reason, Body: payload.Body, CreatedAt: event.CreatedAt,
	}, nil
}

func enrichNoteCorrections(ctx context.Context, db queryContext, issueIDsJSON string, notes []core.Note) error {
	if len(notes) == 0 {
		return nil
	}
	targets := make(map[string]*core.Note, len(notes))
	for i := range notes {
		targets[notes[i].ID] = &notes[i]
	}
	rows, err := db.QueryContext(ctx, `
		SELECT sequence, id, issue_id, actor, payload_json, created_at FROM events
		WHERE issue_id IN (SELECT value FROM json_each(?)) AND event_type = ? ORDER BY sequence ASC`, issueIDsJSON, core.EventTypeCorrectionRecorded)
	if err != nil {
		return fmt.Errorf("list note corrections: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var event core.Event
		if err := rows.Scan(&event.Sequence, &event.ID, &event.IssueID, &event.Actor, &event.PayloadJSON, &event.CreatedAt); err != nil {
			return fmt.Errorf("scan note correction: %w", err)
		}
		correction, err := decodeCorrection(event)
		if err != nil {
			return err
		}
		if note := targets[correction.TargetID]; correction.TargetKind == core.CorrectionTargetNote && note != nil && note.IssueID == event.IssueID {
			note.Superseded = true
			note.SupersededBy = append(note.SupersededBy, correction)
		}
	}
	return rows.Err()
}

func enrichEventCorrections(events []core.Event) error {
	targets := make(map[string]*core.Event, len(events))
	for i := range events {
		targets[events[i].ID] = &events[i]
	}
	for _, event := range events {
		if event.EventType != core.EventTypeCorrectionRecorded {
			continue
		}
		correction, err := decodeCorrection(event)
		if err != nil {
			return err
		}
		if target := targets[correction.TargetID]; correction.TargetKind == core.CorrectionTargetEvent && target != nil {
			target.Superseded = true
			target.SupersededBy = append(target.SupersededBy, correction)
		}
	}
	return nil
}
