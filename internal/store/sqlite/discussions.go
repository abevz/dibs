package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/abevz/dibs/internal/core"
	"github.com/google/uuid"
)

func (s *Store) CreateDiscussion(ctx context.Context, req core.CreateDiscussionRequest) (_ core.Discussion, retErr error) {
	defer classifyError(&retErr)
	req, err := core.NormalizeCreateDiscussion(req)
	if err != nil {
		return core.Discussion{}, err
	}
	operationID := req.OperationID
	req.OperationID = ""
	return writeDiscussion(ctx, s.db, operationID, core.OperationKindDiscussionCreate, req.Project, req.Actor, requestFingerprint(req),
		func(tx *sql.Tx, target string, nowTime time.Time) (core.Discussion, error) {
			issue, err := insertIssue(ctx, tx, target, core.CreateIssueRequest{
				ScopeKind: "project", IssueType: core.DiscussionIssueType,
				Title: req.Title, Description: req.Brief, Tags: req.Tags, Actor: req.Actor,
			}, nowTime)
			if err != nil {
				return core.Discussion{}, err
			}
			moderatorKind := core.DiscussionOwner
			if req.Moderator != core.DiscussionOwner {
				moderatorKind = core.DiscussionAgent
			}
			now := nowTime.Format(time.RFC3339)
			if _, err := tx.ExecContext(ctx, `INSERT INTO discussions
				(issue_id, max_rounds, max_note_bytes, moderator, moderator_kind, phase, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, issue.ID, req.MaxRounds, req.MaxNoteBytes, req.Moderator,
				moderatorKind, core.DiscussionCollecting, now, now); err != nil {
				return core.Discussion{}, err
			}
			for position, participant := range req.Participants {
				if _, err := tx.ExecContext(ctx, `INSERT INTO discussion_participants
					(issue_id, participant, position) VALUES (?, ?, ?)`, issue.ID, participant, position); err != nil {
					return core.Discussion{}, err
				}
			}
			discussion := core.Discussion{
				Issue: issue, Participants: req.Participants, Moderator: req.Moderator, ModeratorKind: moderatorKind,
				MaxRounds: req.MaxRounds, MaxNoteBytes: req.MaxNoteBytes, Phase: core.DiscussionCollecting,
				CurrentRound: 1, CreatedAt: now, UpdatedAt: now,
			}
			discussion.DiscussionRead = discussionReadView(discussion, nil, nil, "", nil)
			return discussion, nil
		})
}

func (s *Store) GetDiscussion(ctx context.Context, issueRef, viewer string, isOperator bool) (_ core.Discussion, retErr error) {
	defer classifyError(&retErr)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return core.Discussion{}, err
	}
	defer tx.Rollback()

	discussion, err := getDiscussion(ctx, tx, issueRef)
	if err != nil {
		return core.Discussion{}, err
	}
	if err := loadDiscussionView(ctx, tx, &discussion, viewer, nil, isOperator); err != nil {
		return core.Discussion{}, err
	}
	return discussion, nil
}

func (s *Store) ReadDiscussionRound(ctx context.Context, issueRef, roundRef, viewer string, isOperator bool) (_ core.DiscussionRound, retErr error) {
	defer classifyError(&retErr)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return core.DiscussionRound{}, err
	}
	defer tx.Rollback()

	discussion, err := getDiscussion(ctx, tx, issueRef)
	if err != nil {
		return core.DiscussionRound{}, err
	}
	var round int
	if roundRef != core.DiscussionSynthesis {
		round, err = strconv.Atoi(roundRef)
		if err != nil || round < 1 || round > discussion.MaxRounds {
			return core.DiscussionRound{}, core.NewAPIError(core.ErrValidationFailed, "round must be within max_rounds or synthesis")
		}
	}
	if err := loadDiscussionView(ctx, tx, &discussion, viewer, &round, isOperator); err != nil {
		return core.DiscussionRound{}, err
	}
	return core.DiscussionRound{
		IssueID: discussion.Issue.ID, Round: round, Kind: discussionNoteKind(round), DiscussionRead: discussion.DiscussionRead,
	}, nil
}

func getDiscussion(ctx context.Context, tx *sql.Tx, issueRef string) (core.Discussion, error) {
	id, err := resolveIssueIDWith(ctx, tx, issueRef)
	if err != nil {
		return core.Discussion{}, err
	}
	var d core.Discussion
	err = tx.QueryRowContext(ctx, `SELECT max_rounds, max_note_bytes, moderator, moderator_kind, phase,
		current_round, round1_revealed_at, synthesis_note_id, created_at, updated_at
		FROM discussions WHERE issue_id = ?`, id).Scan(&d.MaxRounds, &d.MaxNoteBytes, &d.Moderator, &d.ModeratorKind,
		&d.Phase, &d.CurrentRound, &d.Round1RevealedAt, &d.SynthesisNoteID, &d.CreatedAt, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return d, core.NewAPIError(core.ErrNotFound, "discussion not found")
	}
	if err != nil {
		return d, err
	}
	d.Issue, _, err = getIssue(ctx, tx, id, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return d, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT participant FROM discussion_participants WHERE issue_id = ? ORDER BY position`, id)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var participant string
		if err := rows.Scan(&participant); err != nil {
			return d, err
		}
		d.Participants = append(d.Participants, participant)
	}
	return d, rows.Err()
}

func loadDiscussionView(ctx context.Context, tx *sql.Tx, d *core.Discussion, viewer string, round *int, isOperator bool) error {
	viewer = core.NormalizeDiscussionName(viewer)
	if d.Round1RevealedAt == "" && !isOperator && viewer == "" {
		return core.NewAPIError(core.ErrValidationFailed, "viewer is required before Round 1 is revealed")
	}
	var notes []core.DiscussionNote
	var submitted []string
	var err error
	if d.Round1RevealedAt == "" {
		submitted, err = roundSubmitters(ctx, tx, d.Issue.ID, 1)
	} else {
		notes, err = listDiscussionNotes(ctx, tx, d.Issue.ID)
	}
	if err != nil {
		return err
	}
	d.DiscussionRead = discussionReadView(*d, notes, submitted, viewer, round)
	if isOperator && round == nil {
		if !d.Blind {
			for _, note := range notes {
				if note.Round == d.CurrentRound {
					submitted = append(submitted, note.Author)
				}
			}
		}
		sent, pending := []string{}, []string{}
		for _, participant := range d.Participants {
			if slices.Contains(submitted, participant) {
				sent = append(sent, participant)
			} else {
				pending = append(pending, participant)
			}
		}
		d.SubmittedParticipants, d.PendingParticipants = &sent, &pending
	}
	return nil
}

func discussionReadView(d core.Discussion, notes []core.DiscussionNote, submitted []string, viewer string, round *int) core.DiscussionRead {
	view := core.DiscussionRead{
		Blind: d.Round1RevealedAt == "", Revealed: d.Round1RevealedAt != "",
		TotalParticipants: len(d.Participants), Notes: []core.DiscussionNote{},
	}
	if view.Blind {
		view.SubmittedCount = len(submitted)
		view.YourSubmitted = slices.Contains(submitted, viewer)
	} else {
		countRound := d.CurrentRound
		if round != nil {
			countRound = *round
		}
		for _, note := range notes {
			if round == nil || note.Round == *round {
				view.Notes = append(view.Notes, note)
			}
			if note.Round == countRound {
				view.SubmittedCount++
				view.YourSubmitted = view.YourSubmitted || viewer == note.Author
			}
		}
	}
	view.Budget = discussionBudget(d.Issue.Description, d.MaxRounds, view.Blind, len(submitted), notes)
	return view
}

func roundSubmitters(ctx context.Context, tx *sql.Tx, issueID string, round int) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT author FROM discussion_notes WHERE issue_id = ? AND round = ?`, issueID, round)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var authors []string
	for rows.Next() {
		var author string
		if err := rows.Scan(&author); err != nil {
			return nil, err
		}
		authors = append(authors, author)
	}
	return authors, rows.Err()
}

func listDiscussionNotes(ctx context.Context, tx *sql.Tx, issueID string) ([]core.DiscussionNote, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, kind, round, author, body, byte_len, est_tokens, created_at
		FROM discussion_notes WHERE issue_id = ? ORDER BY round, created_at, id`, issueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var notes []core.DiscussionNote
	for rows.Next() {
		note := core.DiscussionNote{IssueID: issueID}
		if err := rows.Scan(&note.ID, &note.Kind, &note.Round, &note.Author, &note.Body, &note.ByteLen, &note.EstTokens, &note.CreatedAt); err != nil {
			return nil, err
		}
		notes = append(notes, note)
	}
	return notes, rows.Err()
}

func discussionBudget(brief string, maxRounds int, blind bool, blindCount int, notes []core.DiscussionNote) core.DiscussionBudget {
	b := core.DiscussionBudget{
		TokenEstimateMethod: "ceil_utf8_bytes_div_4", BriefBytes: len(brief), BriefEstTokens: core.EstimateTokens(brief),
	}
	if blind {
		b.Rounds = []core.RoundBudget{{Round: 1, NotesCount: blindCount}}
		b.EstCumulativeInputTokens = blindCount * b.BriefEstTokens
		return b
	}

	b.Rounds = make([]core.RoundBudget, maxRounds)
	for i := range b.Rounds {
		round := i + 1
		b.Rounds[i] = core.RoundBudget{
			Round: round, Kind: discussionNoteKind(round), Revealed: true, TotalBytes: new(int), EstTokens: new(int),
		}
	}
	for _, note := range notes {
		if note.Round == 0 {
			b.SynthesisBytes, b.SynthesisEstTokens = note.ByteLen, note.EstTokens
			continue
		}
		r := &b.Rounds[note.Round-1]
		r.NotesCount++
		*r.TotalBytes += note.ByteLen
		*r.EstTokens += note.EstTokens
		r.ByParticipant = append(r.ByParticipant, core.ParticipantBudget{
			Participant: note.Author, Bytes: note.ByteLen, EstTokens: note.EstTokens,
		})
	}

	b.TotalWrittenBytes = b.SynthesisBytes
	b.TotalWrittenEstTokens = b.SynthesisEstTokens
	b.EstCumulativeOutputTokens = b.SynthesisEstTokens
	readTokens := b.BriefEstTokens
	for _, r := range b.Rounds {
		slices.SortFunc(r.ByParticipant, func(a, b core.ParticipantBudget) int {
			return strings.Compare(a.Participant, b.Participant)
		})
		b.EstCumulativeInputTokens += r.NotesCount * readTokens
		readTokens += *r.EstTokens
		b.TotalWrittenBytes += *r.TotalBytes
		b.TotalWrittenEstTokens += *r.EstTokens
		b.EstCumulativeOutputTokens += *r.EstTokens
	}
	if b.SynthesisBytes > 0 {
		b.EstCumulativeInputTokens += readTokens
	}
	return b
}

// writeDiscussion binds retries to the canonical issue ID (or project on
// create) and records the exact committed response in the same transaction.
func writeDiscussion[T any](ctx context.Context, db *sql.DB, operationID, kind, target, actor, fingerprint string,
	apply func(*sql.Tx, string, time.Time) (T, error),
) (T, error) {
	var zero T
	if err := core.ValidateOperationID(operationID); err != nil {
		return zero, core.NewAPIError(core.ErrValidationFailed, err.Error())
	}
	for range 2 {
		outcome, err := writeDiscussionAttempt(ctx, db, operationID, kind, target, actor, fingerprint, apply)
		if !errors.Is(err, errOperationRace) {
			return outcome, err
		}
	}
	return zero, core.NewAPIError(core.ErrConflict, "discussion write raced a concurrent operation; retry")
}

func writeDiscussionAttempt[T any](ctx context.Context, db *sql.DB, operationID, kind, target, actor, fingerprint string,
	apply func(*sql.Tx, string, time.Time) (T, error),
) (T, error) {
	var zero T
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if kind != core.OperationKindDiscussionCreate {
		target, err = resolveIssueIDWith(ctx, tx, target)
		if err != nil {
			return zero, err
		}
	}
	if outcome, found, err := replayOperation[T](ctx, tx, operationID, kind, target, fingerprint); found || err != nil {
		return outcome, err
	}
	now := time.Now().UTC()
	outcome, err := apply(tx, target, now)
	if err != nil {
		return zero, err
	}
	if operationID != "" {
		if err := recordOperation(ctx, tx, operationID, kind, target, actor, fingerprint, outcome, now); err != nil {
			return zero, err
		}
	}
	if err := tx.Commit(); err != nil {
		return zero, err
	}
	return outcome, nil
}

func discussionAuthorizationFingerprint(request any, isOperator bool) string {
	return requestFingerprint(struct {
		Request  any
		Operator bool
	}{request, isOperator})
}

func (s *Store) PostDiscussionNote(ctx context.Context, issueRef string, req core.PostDiscussionNoteRequest) (_ core.DiscussionMutation, retErr error) {
	defer classifyError(&retErr)
	op := req.OperationID
	req.OperationID = ""
	req.Author = core.NormalizeDiscussionName(req.Author)
	return writeDiscussion(ctx, s.db, op, core.OperationKindDiscussionNote, issueRef, req.Author, requestFingerprint(req),
		func(tx *sql.Tx, issueID string, nowTime time.Time) (core.DiscussionMutation, error) {
			d, err := getDiscussion(ctx, tx, issueID)
			if err != nil {
				return core.DiscussionMutation{}, err
			}
			if strings.TrimSpace(req.Author) == "" {
				return core.DiscussionMutation{}, core.NewAPIError(core.ErrValidationFailed, "author is required")
			}
			if !slices.Contains(d.Participants, req.Author) {
				return core.DiscussionMutation{}, core.NewAPIError(core.ErrForbidden, "author is not a participant")
			}
			if err := validateCollectingRound(d, req.Round); err != nil {
				return core.DiscussionMutation{}, err
			}
			if err := core.ValidateDiscussionText(req.Body, d.MaxNoteBytes, "body"); err != nil {
				return core.DiscussionMutation{}, err
			}

			submitted, err := roundSubmitters(ctx, tx, issueID, req.Round)
			if err != nil {
				return core.DiscussionMutation{}, err
			}
			if slices.Contains(submitted, req.Author) {
				return core.DiscussionMutation{}, core.NewAPIError(core.ErrConflict, "participant already submitted for this round")
			}
			now := nowTime.Format(time.RFC3339)
			note, err := insertDiscussionNote(ctx, tx, issueID, req.Round, req.Author, req.Body, now)
			if err != nil {
				return core.DiscussionMutation{}, err
			}
			payload := map[string]any{"round": req.Round, "kind": note.Kind}
			actor := req.Author
			if req.Round == 1 {
				actor = "blind_participant"
			} else {
				payload["byte_len"], payload["est_tokens"] = note.ByteLen, note.EstTokens
			}
			if err := insertEvent(ctx, tx, issueID, actor, "discussion_note_added", payload, now); err != nil {
				return core.DiscussionMutation{}, err
			}
			if len(submitted)+1 == len(d.Participants) {
				if err := advanceDiscussion(ctx, tx, &d, "system", "", now); err != nil {
					return core.DiscussionMutation{}, err
				}
			}
			if err := saveDiscussionProgress(ctx, tx, d, now); err != nil {
				return core.DiscussionMutation{}, err
			}

			result := discussionMutation(d)
			note.Body = ""
			result.Note = &note
			return result, nil
		})
}

func validateCollectingRound(d core.Discussion, round int) error {
	if round < 1 || round > d.MaxRounds {
		return core.NewAPIError(core.ErrValidationFailed, "round must be within max_rounds")
	}
	if d.Phase != core.DiscussionCollecting || round != d.CurrentRound {
		return core.NewAPIError(core.ErrConflict, "discussion is not collecting this round")
	}
	return nil
}

func (s *Store) AdvanceDiscussionRound(ctx context.Context, issueRef string, req core.AdvanceDiscussionRoundRequest, isOperator bool) (_ core.DiscussionMutation, retErr error) {
	defer classifyError(&retErr)
	op := req.OperationID
	req.OperationID = ""
	return writeDiscussion(ctx, s.db, op, core.OperationKindDiscussionAdvance, issueRef, req.Actor, discussionAuthorizationFingerprint(req, isOperator),
		func(tx *sql.Tx, issueID string, nowTime time.Time) (core.DiscussionMutation, error) {
			d, err := getDiscussion(ctx, tx, issueID)
			if err != nil {
				return core.DiscussionMutation{}, err
			}
			if err := authorizeDiscussionModerator(d, req.Actor, req.Reason, isOperator); err != nil {
				return core.DiscussionMutation{}, err
			}
			if strings.TrimSpace(req.Reason) == "" {
				return core.DiscussionMutation{}, core.NewAPIError(core.ErrValidationFailed, "advance reason is required")
			}
			if err := validateCollectingRound(d, req.Round); err != nil {
				return core.DiscussionMutation{}, err
			}
			now := nowTime.Format(time.RFC3339)
			if err := advanceDiscussion(ctx, tx, &d, req.Actor, req.Reason, now); err != nil {
				return core.DiscussionMutation{}, err
			}
			if err := saveDiscussionProgress(ctx, tx, d, now); err != nil {
				return core.DiscussionMutation{}, err
			}
			return discussionMutation(d), nil
		})
}

func advanceDiscussion(ctx context.Context, tx *sql.Tx, d *core.Discussion, actor, reason, now string) error {
	completedRound := d.CurrentRound
	if completedRound == 1 {
		d.Round1RevealedAt = now
		if err := insertEvent(ctx, tx, d.Issue.ID, actor, "discussion_round_revealed", map[string]any{"round": 1}, now); err != nil {
			return err
		}
	}
	if completedRound == d.MaxRounds {
		d.Phase = core.DiscussionSynthesis
	} else {
		d.CurrentRound++
	}
	payload := map[string]any{"round": completedRound, "phase": d.Phase, "current_round": d.CurrentRound}
	if reason != "" {
		payload["reason"] = reason
	}
	return insertEvent(ctx, tx, d.Issue.ID, actor, "discussion_round_advanced", payload, now)
}

func (s *Store) SynthesizeDiscussion(ctx context.Context, issueRef string, req core.SynthesizeDiscussionRequest, isOperator bool) (_ core.DiscussionMutation, retErr error) {
	defer classifyError(&retErr)
	op := req.OperationID
	req.OperationID = ""
	return writeDiscussion(ctx, s.db, op, core.OperationKindDiscussionSynthesize, issueRef, req.Actor, discussionAuthorizationFingerprint(req, isOperator),
		func(tx *sql.Tx, issueID string, nowTime time.Time) (core.DiscussionMutation, error) {
			d, err := getDiscussion(ctx, tx, issueID)
			if err != nil {
				return core.DiscussionMutation{}, err
			}
			if err := authorizeDiscussionModerator(d, req.Actor, req.Reason, isOperator); err != nil {
				return core.DiscussionMutation{}, err
			}
			if d.Phase != core.DiscussionSynthesis || d.SynthesisNoteID != "" {
				return core.DiscussionMutation{}, core.NewAPIError(core.ErrConflict, "discussion does not accept a synthesis")
			}
			if err := core.ValidateDiscussionText(req.Body, core.DiscussionSynthesisMaxBytes(d.MaxNoteBytes), "body"); err != nil {
				return core.DiscussionMutation{}, err
			}
			if err := core.ValidateDiscussionDisagreements(req.Disagreements); err != nil {
				return core.DiscussionMutation{}, err
			}

			now := nowTime.Format(time.RFC3339)
			note, err := insertDiscussionNote(ctx, tx, issueID, 0, req.Actor, req.Body, now)
			if err != nil {
				return core.DiscussionMutation{}, err
			}
			d.SynthesisNoteID = note.ID
			if _, err := tx.ExecContext(ctx, `UPDATE discussions SET synthesis_note_id = ? WHERE issue_id = ?`, note.ID, issueID); err != nil {
				return core.DiscussionMutation{}, err
			}
			payload := map[string]any{"byte_len": note.ByteLen, "est_tokens": note.EstTokens}
			if req.Reason != "" {
				payload["reason"] = req.Reason
			}
			if err := insertEvent(ctx, tx, issueID, req.Actor, "discussion_synthesized", payload, now); err != nil {
				return core.DiscussionMutation{}, err
			}
			if req.Close == nil || *req.Close {
				if err := closeDiscussion(ctx, tx, &d, req.Actor, "done", req.Reason, now); err != nil {
					return core.DiscussionMutation{}, err
				}
			} else if err := saveDiscussionProgress(ctx, tx, d, now); err != nil {
				return core.DiscussionMutation{}, err
			}

			notes, err := listDiscussionNotes(ctx, tx, issueID)
			if err != nil {
				return core.DiscussionMutation{}, err
			}
			budget := discussionBudget(d.Issue.Description, d.MaxRounds, false, 0, notes)
			result := discussionMutation(d)
			result.Note, result.Budget, result.Disagreements = &note, &budget, req.Disagreements
			return result, nil
		})
}

func (s *Store) CloseDiscussion(ctx context.Context, issueRef string, req core.CloseDiscussionRequest, isOperator bool) (_ core.DiscussionMutation, retErr error) {
	defer classifyError(&retErr)
	op := req.OperationID
	req.OperationID = ""
	return writeDiscussion(ctx, s.db, op, core.OperationKindDiscussionClose, issueRef, req.Actor, discussionAuthorizationFingerprint(req, isOperator),
		func(tx *sql.Tx, issueID string, nowTime time.Time) (core.DiscussionMutation, error) {
			d, err := getDiscussion(ctx, tx, issueID)
			if err != nil {
				return core.DiscussionMutation{}, err
			}
			if err := validateResolution(req.Resolution); err != nil {
				return core.DiscussionMutation{}, err
			}
			if req.Resolution == "cancelled" {
				if !isOperator {
					return core.DiscussionMutation{}, core.NewAPIError(core.ErrForbidden, "cancellation requires operator authentication")
				}
				if err := validateOperatorIdentity(req.Actor, req.Reason); err != nil {
					return core.DiscussionMutation{}, err
				}
			} else if err := authorizeDiscussionModerator(d, req.Actor, req.Reason, isOperator); err != nil {
				return core.DiscussionMutation{}, err
			}
			if err := closeDiscussion(ctx, tx, &d, req.Actor, req.Resolution, req.Reason, nowTime.Format(time.RFC3339)); err != nil {
				return core.DiscussionMutation{}, err
			}
			return discussionMutation(d), nil
		})
}

func authorizeDiscussionModerator(d core.Discussion, actor, reason string, isOperator bool) error {
	if strings.TrimSpace(actor) == "" {
		return core.NewAPIError(core.ErrValidationFailed, "actor is required")
	}
	if d.ModeratorKind == core.DiscussionAgent && core.NormalizeDiscussionName(actor) == d.Moderator {
		return nil
	}
	if !isOperator {
		return core.NewAPIError(core.ErrForbidden, "moderator or operator authorization required")
	}
	if d.ModeratorKind == core.DiscussionAgent && strings.TrimSpace(reason) == "" {
		return core.NewAPIError(core.ErrValidationFailed, "operator fallback reason is required")
	}
	return nil
}

func insertDiscussionNote(ctx context.Context, tx *sql.Tx, issueID string, round int, author, body, now string) (core.DiscussionNote, error) {
	note := core.DiscussionNote{
		ID: uuid.NewString(), IssueID: issueID, Round: round, Kind: discussionNoteKind(round),
		Author: author, Body: body, ByteLen: len(body), EstTokens: core.EstimateTokens(body), CreatedAt: now,
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO discussion_notes
		(id, issue_id, kind, round, author, body, byte_len, est_tokens, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, note.ID, issueID, note.Kind, round, author, body, note.ByteLen, note.EstTokens, now)
	return note, err
}

func discussionNoteKind(round int) string {
	switch round {
	case 0:
		return core.DiscussionSynthesis
	case 1:
		return core.DiscussionPosition
	default:
		return core.DiscussionCritique
	}
}

func saveDiscussionProgress(ctx context.Context, tx *sql.Tx, d core.Discussion, now string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE discussions SET phase = ?, current_round = ?, round1_revealed_at = ?,
		updated_at = ? WHERE issue_id = ?`, d.Phase, d.CurrentRound, d.Round1RevealedAt, now, d.Issue.ID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE issues SET version = version + 1, updated_at = ? WHERE id = ?`, now, d.Issue.ID)
	return err
}

func markDiscussionClosed(ctx context.Context, tx *sql.Tx, issueID, resolution, now string) error {
	result, err := tx.ExecContext(ctx, `UPDATE discussions SET phase = 'closed', updated_at = ?
		WHERE issue_id = ? AND phase != 'closed' AND (? != 'done' OR synthesis_note_id != '')`, now, issueID, resolution)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return core.NewAPIError(core.ErrConflict, "discussion is already closed or missing its synthesis")
	}
	return nil
}

func closeDiscussion(ctx context.Context, tx *sql.Tx, d *core.Discussion, actor, resolution, reason, now string) error {
	if err := markDiscussionClosed(ctx, tx, d.Issue.ID, resolution, now); err != nil {
		return err
	}
	if _, err := updateTerminalIssue(ctx, tx, d.Issue, resolution, now); err != nil {
		return err
	}
	d.Phase, d.Issue.Status = core.DiscussionClosed, resolution
	payload := map[string]any{"resolution": resolution}
	if reason != "" {
		payload["reason"] = reason
	}
	return insertEvent(ctx, tx, d.Issue.ID, actor, "discussion_closed", payload, now)
}

func discussionMutation(d core.Discussion) core.DiscussionMutation {
	return core.DiscussionMutation{
		IssueID: d.Issue.ID, Phase: d.Phase, CurrentRound: d.CurrentRound,
		Revealed: d.Round1RevealedAt != "", Status: d.Issue.Status,
	}
}
