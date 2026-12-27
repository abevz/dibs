package sqlite

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/migrations"
)

func reapBatch(t *testing.T, db *sql.DB, now time.Time, limit, want int) {
	t.Helper()
	got, err := NewStore(db).ReapOperations(t.Context(), now, limit)
	if err != nil || got != want {
		t.Fatalf("reaped %d operations, want %d: %v", got, want, err)
	}
}

func requireTombstone(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	var status, payload string
	if err := db.QueryRow(`SELECT status, outcome_json FROM operations WHERE operation_id=?`, id).Scan(&status, &payload); err != nil {
		t.Fatal(err)
	}
	if status != "expired" || payload != "" {
		t.Fatalf("status %q, payload length %d, want expired and empty", status, len(payload))
	}
}

func requireExpiredReplay(t *testing.T, err error, target string) {
	t.Helper()
	requireIdempotencyConflict(t, err)
	if !strings.Contains(err.Error(), "expired") || !strings.Contains(err.Error(), target) {
		t.Fatalf("missing expiry or target %q: %v", target, err)
	}
}

func TestReapOperationsClaim(t *testing.T) {
	for _, state := range []string{"expired", "released", "replaced"} {
		t.Run(state, func(t *testing.T) {
			ctx := t.Context()
			db := newTestDB(t)
			issue := seedClaimableIssue(t, db, "claim retention")
			req := claimReq("worker", 3600, testOperationID)
			claim, err := ClaimIssueWithOperation(ctx, db, issue.ID, req)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			if _, err := db.Exec(`UPDATE operations SET retain_until=?`, now.Format(time.RFC3339)); err != nil {
				t.Fatal(err)
			}
			reapBatch(t, db, now, 1, 0)
			replay, err := ClaimIssueWithOperation(ctx, db, issue.ID, req)
			if err != nil || replay.LeaseToken == "" || replay.LeaseToken != claim.LeaseToken {
				t.Fatalf("active claim no longer replayable: %v", err)
			}

			if state == "expired" {
				now, err = time.Parse(time.RFC3339, claim.ExpiresAt)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				if err := ReleaseLease(ctx, db, issue.ID, claim.LeaseToken, claim.LeaseGeneration, now); err != nil {
					t.Fatal(err)
				}
				if state == "replaced" {
					if _, err := ClaimIssue(ctx, db, issue.ID, "replacement", 3600); err != nil {
						t.Fatal(err)
					}
				}
			}
			reapBatch(t, db, now, 1, 1)
			requireTombstone(t, db, testOperationID)
			_, err = ClaimIssueWithOperation(ctx, db, issue.ID, req)
			requireExpiredReplay(t, err, issue.ID)
			if strings.Contains(err.Error(), claim.LeaseToken) {
				t.Fatal("expired replay disclosed a lease token")
			}
		})
	}
}

func TestReapOperationsProtectsEachLiveClaimIdentifier(t *testing.T) {
	for _, field := range []string{"attempt_id", "lease_generation", "lease_token"} {
		t.Run(field, func(t *testing.T) {
			db := newTestDB(t)
			issue := seedClaimableIssue(t, db, "live attempt")
			claim, err := ClaimIssueWithOperation(t.Context(), db, issue.ID, claimReq("worker", 3600, testOperationID))
			if err != nil {
				t.Fatal(err)
			}
			// Isolate each guard by leaving only one matching identifier.
			payload := map[string]any{"attempt_id": claim.AttemptID, "lease_generation": claim.LeaseGeneration, "lease_token": claim.LeaseToken}
			if _, err := db.Exec(`UPDATE operations SET retain_until=created_at, outcome_json=?`,
				mustJSON(t, map[string]any{field: payload[field]})); err != nil {
				t.Fatal(err)
			}
			reapBatch(t, db, time.Now(), 1, 0)
		})
	}
}

func TestReapOperationsCreate(t *testing.T) {
	db := newTestDB(t)
	ctx := t.Context()
	if _, err := CreateProject(ctx, db, "race", "Race", ""); err != nil {
		t.Fatal(err)
	}
	req := createOperationRequest(testOperationID, "once")
	issue, err := CreateIssue(ctx, db, "race", req)
	if err != nil {
		t.Fatal(err)
	}
	reapBatch(t, db, time.Now(), 2, 0)
	if replay, err := CreateIssue(ctx, db, "race", req); err != nil || replay.ID != issue.ID {
		t.Fatalf("unexpired create replay: %v", err)
	}
	reapBatch(t, db, time.Now().Add(OperationRetention), 2, 1)
	requireTombstone(t, db, req.OperationID)
	reapBatch(t, db, time.Now().Add(365*24*time.Hour), 2, 0)
	_, err = CreateIssue(ctx, db, "race", req)
	requireExpiredReplay(t, err, issue.ShortID)
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM issues`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("issue count = %d, want 1: %v", count, err)
	}

	_, wrongKind := ClaimIssueWithOperation(ctx, db, issue.ID, claimReq("worker", 3600, req.OperationID))
	_, wrongTarget := CreateIssue(ctx, db, "other", req)
	req.Title = "changed"
	_, wrongFingerprint := CreateIssue(ctx, db, "race", req)
	for _, mismatch := range []error{wrongKind, wrongTarget, wrongFingerprint} {
		requireIdempotencyConflict(t, mismatch)
		if strings.Contains(mismatch.Error(), "expired") || strings.Contains(mismatch.Error(), issue.ShortID) {
			t.Fatalf("mismatch disclosed tombstone: %v", mismatch)
		}
	}
}

func TestReapOperationsLifecycle(t *testing.T) {
	for _, kind := range []string{"close", "handoff", "release", "update"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			db := newTestDB(t)
			issue := seedClaimableIssue(t, db, kind)
			claim, err := ClaimIssue(ctx, db, issue.ID, "worker", 3600)
			if err != nil {
				t.Fatal(err)
			}
			token, gen := claim.LeaseToken, claim.LeaseGeneration
			run := func() error {
				switch kind {
				case "close":
					_, err := CloseIssue(ctx, db, issue.ID, core.CloseIssueRequest{
						Resolution: "done", ExpectedVersion: claim.Version, Actor: "worker", Note: "done",
						LeaseToken: token, LeaseGeneration: gen, OperationID: testOperationID})
					return err
				case "handoff":
					_, err := HandoffLease(ctx, db, issue.ID, core.HandoffRequest{
						Note: "HANDOFF: review", LeaseToken: token, LeaseGeneration: gen, OperationID: testOperationID})
					return err
				case "release":
					return ReleaseLeaseWithOperation(ctx, db, issue.ID, core.ReleaseRequest{
						LeaseToken: token, LeaseGeneration: gen, OperationID: testOperationID}, time.Now())
				case "update":
					_, err := UpdateIssue(ctx, db, issue.ID, core.UpdateIssueRequest{
						Title: "updated", ExpectedVersion: claim.Version, Actor: "worker",
						LeaseToken: token, LeaseGeneration: gen, OperationID: testOperationID})
					return err
				}
				return fmt.Errorf("unknown kind %q", kind)
			}
			if err := run(); err != nil {
				t.Fatal(err)
			}
			reapBatch(t, db, time.Now().Add(OperationRetention), 1, 1)
			requireTombstone(t, db, testOperationID)
			changes := func() int {
				var n int
				if err := db.QueryRow("SELECT total_changes()").Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			before := changes()
			requireExpiredReplay(t, run(), issue.ID)
			if changes() != before {
				t.Fatal("replay wrote to the database")
			}
		})
	}
}

func TestReapOperationsBatch(t *testing.T) {
	db := newTestDB(t)
	ctx := t.Context()
	issue := seedClaimableIssue(t, db, "oldest protected")
	if _, err := ClaimIssueWithOperation(ctx, db, issue.ID, claimReq("worker", 3600, testOperationID)); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		req := core.CreateIssueRequest{ScopeKind: "project", Title: "batch", OperationID: fmt.Sprintf("batch-operation-%d", i)}
		if _, err := CreateIssue(ctx, db, "ops", req); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`UPDATE operations SET retain_until=created_at`); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, want := range []int{2, 2, 1, 0} {
		reapBatch(t, db, now, 2, want)
	}
	for i := range 5 {
		requireTombstone(t, db, fmt.Sprintf("batch-operation-%d", i))
	}
}

func TestOperationTombstoneMigration(t *testing.T) {
	db, err := openTestMemoryDB()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	if err := Migrate(ctx, db, embeddedMigrations(t, "0009_operation_ledger.sql")); err != nil {
		t.Fatal(err)
	}
	const created = "2026-07-03T19:35:00Z"
	const retained = "2026-08-02T19:35:00Z"
	const outcome = `{"short_id":"ops-1","title":"legacy"}`
	if _, err := db.Exec(`INSERT INTO operations VALUES (?, 'create', 'ops', 'owner', 'fingerprint', 'completed', ?, ?, ?)`,
		testOperationID, outcome, created, retained); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT outcome_json FROM operations WHERE status='completed'`).Scan(&got); err != nil || got != outcome {
		t.Fatalf("migration changed completed outcome: %v", err)
	}
	reapBatch(t, db, time.Date(2026, 8, 2, 19, 35, 0, 0, time.UTC), 0, 1)
	requireTombstone(t, db, testOperationID)
	if err := db.QueryRow(`SELECT created_short_id FROM operations WHERE operation_id=? AND operation_kind='create'
		AND target_id='ops' AND actor='owner' AND fingerprint='fingerprint' AND created_at=? AND retain_until=?`,
		testOperationID, created, retained).Scan(&got); err != nil || got != "ops-1" {
		t.Fatalf("tombstone lost original identity: %v", err)
	}
}
