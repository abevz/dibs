package sqlite

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/migrations"
)

func discussionFixture(t *testing.T, rounds int, moderator string) (*Store, core.Discussion) {
	t.Helper()
	st := NewStore(newMemoryTestDB(t))
	if _, err := st.CreateProject(t.Context(), "test", "Test", ""); err != nil {
		t.Fatal(err)
	}
	req := core.CreateDiscussionRequest{
		Project: "test", Title: "Question", Brief: "Brief", Participants: []string{"alpha", "beta"},
		MaxRounds: rounds, MaxNoteBytes: 256, Moderator: moderator, Actor: "creator", OperationID: "test-discussion-create",
	}
	d, err := st.CreateDiscussion(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := st.CreateDiscussion(t.Context(), req)
	if err != nil || !reflect.DeepEqual(replay, d) {
		t.Fatalf("create replay: %+v, %v", replay, err)
	}
	return st, d
}

func requireDiscussionCode(t *testing.T, err error, code string) {
	t.Helper()
	var apiErr core.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
}

func TestDiscussionBlindRevealAndBudget(t *testing.T) {
	ctx := t.Context()
	st, d := discussionFixture(t, 2, "alpha")
	id := d.Issue.ID
	_, err := st.GetDiscussion(ctx, id, "", false)
	requireDiscussionCode(t, err, core.ErrValidationFailed)
	req := core.PostDiscussionNoteRequest{Round: 1, Author: " ALPHA ", Body: "private-alpha", OperationID: "test-discussion-note"}
	first, err := st.PostDiscussionNote(ctx, id, req)
	if err != nil || first.Note == nil || first.Note.Body != "" || first.Note.ByteLen != 13 {
		t.Fatalf("post: %+v, %v", first, err)
	}
	replay, err := st.PostDiscussionNote(ctx, d.Issue.ShortID, req)
	if err != nil || !reflect.DeepEqual(first, replay) {
		t.Fatalf("note replay: %+v, %v", replay, err)
	}
	req.Body = "changed"
	_, err = st.PostDiscussionNote(ctx, id, req)
	requireDiscussionCode(t, err, core.ErrIdempotencyConflict)
	req.OperationID = ""
	_, err = st.PostDiscussionNote(ctx, id, req)
	requireDiscussionCode(t, err, core.ErrConflict)
	for _, viewer := range []string{"alpha", "beta", "spoofed"} {
		r, err := st.ReadDiscussionRound(ctx, id, "1", viewer, false)
		if err != nil || !r.Blind || r.Revealed || len(r.Notes) != 0 || r.Notes == nil || r.YourSubmitted != (viewer == "alpha") ||
			r.SubmittedCount != 1 || r.TotalParticipants != 2 || r.Budget.Rounds[0].TotalBytes != nil || r.Budget.EstCumulativeOutputTokens != 0 {
			t.Fatalf("blind round as %s: %+v, %v", viewer, r, err)
		}
	}
	op, err := st.GetDiscussion(ctx, id, "", true)
	if err != nil || len(op.Notes) != 0 || op.SubmittedParticipants == nil || !reflect.DeepEqual(*op.SubmittedParticipants, []string{"alpha"}) ||
		op.PendingParticipants == nil || !reflect.DeepEqual(*op.PendingParticipants, []string{"beta"}) {
		t.Fatalf("operator status: %+v, %v", op, err)
	}
	notes, err := st.ListNotes(ctx, id)
	if err != nil || len(notes) != 0 {
		t.Fatalf("generic notes: %+v, %v", notes, err)
	}
	events, err := st.ListEvents(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		b, _ := json.Marshal(event)
		if bytes.Contains(b, []byte("private-alpha")) || bytes.Contains(b, []byte("Brief")) {
			t.Fatalf("leaked event %s", b)
		}
		if event.EventType == "discussion_note_added" && (event.Actor != "blind_participant" || bytes.Contains(b, []byte("byte_len"))) {
			t.Fatalf("blind event %s", b)
		}
	}
	if ready, err := st.ListReadyIssues(ctx, d.Issue.ProjectID, "", nil); err != nil || len(ready) != 0 {
		t.Fatalf("ready = %+v, %v", ready, err)
	}
	_, err = st.ClaimIssue(ctx, id, "alpha", 120)
	requireDiscussionCode(t, err, core.ErrValidationFailed)
	if _, err := st.PostDiscussionNote(ctx, id, core.PostDiscussionNoteRequest{Round: 1, Author: "beta", Body: "1234"}); err != nil {
		t.Fatal(err)
	}
	r, err := st.ReadDiscussionRound(ctx, id, "1", "", false)
	if err != nil || !r.Revealed || len(r.Notes) != 2 || *r.Budget.Rounds[0].TotalBytes != 17 {
		t.Fatalf("revealed round: %+v, %v", r, err)
	}
	for _, author := range []string{"alpha", "beta"} {
		if _, err := st.PostDiscussionNote(ctx, id, core.PostDiscussionNoteRequest{Round: 2, Author: author, Body: "12345"}); err != nil {
			t.Fatal(err)
		}
	}
	synthesis, err := st.SynthesizeDiscussion(ctx, id, core.SynthesizeDiscussionRequest{Actor: "alpha", Body: "1234"}, false)
	if err != nil || synthesis.Phase != core.DiscussionClosed || synthesis.Status != "done" || synthesis.Budget == nil {
		t.Fatalf("synthesis: %+v, %v", synthesis, err)
	}
	b := synthesis.Budget
	if b.EstCumulativeInputTokens != 29 || b.EstCumulativeOutputTokens != 10 || b.TotalWrittenBytes != 31 || b.TotalWrittenEstTokens != 10 {
		t.Fatalf("unexpected budget: %+v", b)
	}
}

func TestDiscussionGuards(t *testing.T) {
	ctx := t.Context()
	st, d := discussionFixture(t, 1, "owner")
	id := d.Issue.ID
	for _, tc := range []struct {
		name, code string
		run        func() error
	}{
		{"generic create", core.ErrValidationFailed, func() error {
			_, err := st.CreateIssue(ctx, "test", core.CreateIssueRequest{IssueType: "discussion"})
			return err
		}},
		{"generic update type", core.ErrValidationFailed, func() error {
			_, err := st.UpdateIssue(ctx, id, core.UpdateIssueRequest{IssueType: "bug", ExpectedVersion: 1})
			return err
		}},
		{"generic update status", core.ErrValidationFailed, func() error {
			_, err := st.UpdateIssue(ctx, id, core.UpdateIssueRequest{Status: "in_progress", ExpectedVersion: 1})
			return err
		}},
		{"generic note", core.ErrValidationFailed, func() error {
			_, err := st.CreateNote(ctx, id, core.CreateNoteRequest{Author: "alpha", Body: "block"})
			return err
		}},
		{"generic close", core.ErrValidationFailed, func() error {
			_, err := st.CloseIssue(ctx, id, core.CloseIssueRequest{Actor: "alpha", Resolution: "done", ExpectedVersion: 1, LeaseToken: "unused", LeaseGeneration: 1})
			return err
		}},
		{"generic operator done without synthesis", core.ErrConflict, func() error {
			_, err := st.OperatorCloseIssue(ctx, id, core.OperatorCloseIssueRequest{Actor: "owner", Reason: "test", Resolution: "done", ExpectedVersion: 1})
			return err
		}},
		{"not participant", core.ErrForbidden, func() error {
			_, err := st.PostDiscussionNote(ctx, id, core.PostDiscussionNoteRequest{Round: 1, Author: "other", Body: "test"})
			return err
		}},
		{"out of range", core.ErrValidationFailed, func() error {
			_, err := st.PostDiscussionNote(ctx, id, core.PostDiscussionNoteRequest{Round: 2, Author: "alpha", Body: "test"})
			return err
		}},
		{"UTF-8 byte limit", core.ErrValidationFailed, func() error {
			_, err := st.PostDiscussionNote(ctx, id, core.PostDiscussionNoteRequest{Round: 1, Author: "alpha", Body: strings.Repeat("я", 129)})
			return err
		}},
		{"asserted owner", core.ErrForbidden, func() error {
			_, err := st.AdvanceDiscussionRound(ctx, id, core.AdvanceDiscussionRoundRequest{Round: 1, Actor: "owner", Reason: "test"}, false)
			return err
		}},
		{"cancel by participant", core.ErrForbidden, func() error {
			_, err := st.CloseDiscussion(ctx, id, core.CloseDiscussionRequest{Actor: "alpha", Resolution: "cancelled", Reason: "test"}, false)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) { requireDiscussionCode(t, tc.run(), tc.code) })
	}
	advance := core.AdvanceDiscussionRoundRequest{Round: 1, Actor: "owner", Reason: "stalled", OperationID: "early-advance"}
	for range 2 {
		res, err := st.AdvanceDiscussionRound(ctx, id, advance, true)
		if err != nil || !res.Revealed || res.Phase != core.DiscussionSynthesis {
			t.Fatalf("advance: %+v, %v", res, err)
		}
	}
	no := false
	req := core.SynthesizeDiscussionRequest{Actor: "owner", Body: "summary", Close: &no, OperationID: "explicit-synthesis"}
	for range 2 {
		result, err := st.SynthesizeDiscussion(ctx, id, req, true)
		if err != nil || result.Phase != core.DiscussionSynthesis || result.Status != "open" {
			t.Fatalf("synthesis: %+v, %v", result, err)
		}
	}
	closeReq := core.CloseDiscussionRequest{Actor: "owner", Resolution: "done", OperationID: "explicit-close"}
	for range 2 {
		result, err := st.CloseDiscussion(ctx, id, closeReq, true)
		if err != nil || result.Phase != core.DiscussionClosed || result.Status != "done" {
			t.Fatalf("close: %+v, %v", result, err)
		}
	}
	closed, err := st.GetDiscussion(ctx, id, "", false)
	if err != nil || closed.Issue.ClosedAt == "" {
		t.Fatalf("closed: %+v, %v", closed, err)
	}
	_, err = st.OperatorReopenIssue(ctx, id, core.OperatorReopenIssueRequest{Actor: "owner", Reason: "test", ExpectedVersion: closed.Issue.Version})
	requireDiscussionCode(t, err, core.ErrValidationFailed)
}

func TestDiscussionCancelKeepsRoundBlind(t *testing.T) {
	for _, generic := range []bool{false, true} {
		st, d := discussionFixture(t, 3, "alpha")
		ctx := t.Context()
		id := d.Issue.ID
		if _, err := st.PostDiscussionNote(ctx, id, core.PostDiscussionNoteRequest{Round: 1, Author: "alpha", Body: "hidden"}); err != nil {
			t.Fatal(err)
		}
		if generic {
			_, err := st.OperatorCloseIssue(ctx, id, core.OperatorCloseIssueRequest{Actor: "owner", Reason: "test", Resolution: "cancelled", ExpectedVersion: 2})
			if err != nil {
				t.Fatal(err)
			}
		} else {
			_, err := st.CloseDiscussion(ctx, id, core.CloseDiscussionRequest{Actor: "owner", Reason: "test", Resolution: "cancelled"}, true)
			if err != nil {
				t.Fatal(err)
			}
		}
		closed, err := st.GetDiscussion(ctx, id, "", true)
		if err != nil || !closed.Blind || len(closed.Notes) != 0 || closed.Phase != core.DiscussionClosed || closed.Issue.Status != "cancelled" {
			t.Fatalf("closed: %+v, %v", closed, err)
		}
	}
}

func TestDiscussionMigrationPreservesIssueRows(t *testing.T) {
	db, err := sql.Open("sqlite", "file::memory:?_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := t.Context()
	names, err := fs.Glob(migrations.FS, "00*.sql")
	if err != nil {
		t.Fatal(err)
	}
	var legacy []string
	for _, name := range names {
		if name < "0014" {
			legacy = append(legacy, name)
		}
	}
	if err = Migrate(ctx, db, embeddedMigrations(t, legacy...)); err != nil {
		t.Fatal(err)
	}
	st := NewStore(db)
	if _, err := st.CreateProject(ctx, "test", "Test", ""); err != nil {
		t.Fatal(err)
	}
	issue, err := st.CreateIssue(ctx, "test", core.CreateIssueRequest{
		Title: "Preserved", Actor: "writer", ScopeKind: "project", IssueType: "bug",
		ExternalKey: "legacy:123", AcceptanceCriteria: "preserve all columns", Tags: []string{"test/keep"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateNote(ctx, issue.ID, core.CreateNoteRequest{Author: "writer", Body: "existing note"}); err != nil {
		t.Fatal(err)
	}
	claim, err := st.ClaimIssue(ctx, issue.ID, "writer", 120)
	if err != nil {
		t.Fatal(err)
	}
	const timestamp = "2026-07-03T19:35:00Z"
	for _, query := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO issue_evidence(id,issue_id,kind,path,source_path,sha256,size,created_at)
		  VALUES ('evidence',?,'review','review.md','source.md','digest',5,?)`, []any{issue.ID, timestamp}},
		{`INSERT INTO control_changes(target_kind,target_id,action,reason,actor,set_at)
		  VALUES ('issue',?,'pause','test','owner',?)`, []any{issue.ID, timestamp}},
		{`INSERT INTO control_bindings VALUES (?,?,'worktree')`, []any{issue.ID, claim.LeaseGeneration}},
		{`INSERT INTO control_observations VALUES (?,?,1)`, []any{issue.ID, claim.LeaseGeneration}},
		{`INSERT INTO control_retired_attempts VALUES (?,?)`, []any{issue.ID, claim.LeaseGeneration}},
	} {
		if _, err := db.ExecContext(ctx, query.sql, query.args...); err != nil {
			t.Fatal(err)
		}
	}
	before, beforeLease, err := st.GetIssue(ctx, issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	after, afterLease, err := st.GetIssue(ctx, issue.ID)
	if err != nil || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(beforeLease, afterLease) {
		t.Fatalf("issue or lease changed, err=%v", err)
	}
	for _, table := range []string{"notes", "issue_tags", "leases", "issue_evidence", "control_changes", "control_bindings", "control_observations", "control_retired_attempts"} {
		var n int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("%s: count %d, %v", table, n, err)
		}
	}
	var count, enabled int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE tbl_name='issues' AND name IN
		('idx_issues_project_status_priority','idx_issues_repo_status','idx_issues_worktree_status',
		'idx_issues_project_type_status','idx_issues_external_key')`).Scan(&count); err != nil || count != 5 {
		t.Fatalf("indexes %d: %v", count, err)
	}
	if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&enabled); err != nil || enabled != 1 {
		t.Fatalf("foreign_keys=%d: %v", enabled, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&count); err != nil || count != 0 {
		t.Fatalf("violations=%d: %v", count, err)
	}
	d, err := st.CreateDiscussion(ctx, core.CreateDiscussionRequest{Project: "test", Title: "new", Brief: "test", Actor: "writer", Participants: []string{"alpha", "beta"}})
	if err != nil || d.Issue.IssueType != "discussion" {
		t.Fatalf("create after upgrade: %+v, %v", d, err)
	}
}

func TestDiscussionMigrationRollsBackOnForeignKeyViolation(t *testing.T) {
	db := newMemoryTestDB(t)
	bad := fstest.MapFS{"9999_invalid_fk.sql": {Data: []byte(`-- dibs:migration:rebuild_with_fk_off
		INSERT INTO notes VALUES ('orphan','missing','author','body','2026-07-03T19:35:00Z');`)}}
	if err := Migrate(t.Context(), db, bad); err == nil || !strings.Contains(err.Error(), "foreign_key_check") {
		t.Fatalf("migration error: %v", err)
	}
	for query, want := range map[string]int{
		"PRAGMA foreign_keys":        1,
		"SELECT count(*) FROM notes": 0,
		"SELECT count(*) FROM _migrations WHERE name='9999_invalid_fk.sql'": 0,
	} {
		var got int
		if err := db.QueryRowContext(t.Context(), query).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d want %d: %v", query, got, want, err)
		}
	}
}

func TestDiscussionThreeRoundsAndFallback(t *testing.T) {
	st, d := discussionFixture(t, 3, "alpha")
	ctx, id := t.Context(), d.Issue.ID
	advance := core.AdvanceDiscussionRoundRequest{Round: 1, Actor: "owner"}
	_, err := st.AdvanceDiscussionRound(ctx, id, advance, true)
	requireDiscussionCode(t, err, core.ErrValidationFailed)
	advance.Reason = "participant unavailable"
	r, err := st.AdvanceDiscussionRound(ctx, id, advance, true)
	if err != nil || r.CurrentRound != 2 || !r.Revealed {
		t.Fatalf("early reveal: %+v, %v", r, err)
	}
	for round := 2; round <= 3; round++ {
		for _, author := range []string{"alpha", "beta"} {
			r, err = st.PostDiscussionNote(ctx, id, core.PostDiscussionNoteRequest{
				Round: round, Author: author, Body: strings.Repeat("я", 128),
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		if round == 2 && (r.Phase != core.DiscussionCollecting || r.CurrentRound != 3) {
			t.Fatalf("expected third round: %+v", r)
		}
	}
	yes := true
	req := core.SynthesizeDiscussionRequest{Actor: "owner", Reason: "fallback moderator", Close: &yes, Body: "summary",
		Disagreements: []core.DiscussionDisagreement{{Kind: "unknown"}}}
	_, err = st.SynthesizeDiscussion(ctx, id, req, true)
	requireDiscussionCode(t, err, core.ErrValidationFailed)
	req.Disagreements[0].Kind = "fact"
	req.Body = strings.Repeat("x", 16385)
	_, err = st.SynthesizeDiscussion(ctx, id, req, true)
	requireDiscussionCode(t, err, core.ErrValidationFailed)
	req.Body = "summary"
	r, err = st.SynthesizeDiscussion(ctx, id, req, true)
	if err != nil || r.Phase != core.DiscussionClosed || len(r.Disagreements) != 1 {
		t.Fatalf("fallback synthesis: %+v, %v", r, err)
	}
}
