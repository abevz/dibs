package e2e

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestOperationsReaper(t *testing.T) {
	t.Parallel()
	h := NewHarness(t)
	h.StartDaemon("DIBS_OPERATIONS_REAP_INTERVAL=100ms")
	h.SeedProject("demo")

	const createID = "reaper-create-001"
	const activeID = "reaper-claim-active"
	const closedID = "reaper-claim-closed"
	created := h.CreateIssue("demo", "Original", "--operation-id", createID)
	active := h.CreateIssue("demo", "Active")
	closed := h.CreateIssue("demo", "Closed")
	h.RunCLI("issue", "claim", active, "--operation-id", activeID).RequireSuccess(t)
	h.RunCLI("issue", "claim", closed, "--operation-id", closedID).RequireSuccess(t)
	h.closeIssue(closed, nil, "Finished")

	// Only the retention clock is adjusted in the harness's private database.
	db, err := sql.Open("sqlite", h.DB+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	readClaim := func(id string) string {
		t.Helper()
		var outcome string
		if err := db.QueryRow(`SELECT outcome_json FROM operations WHERE operation_id=? AND status='completed'`, id).Scan(&outcome); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(outcome, `"lease_token"`) {
			t.Fatal("claim missing token before scrub")
		}
		return outcome
	}
	before := readClaim(activeID)
	readClaim(closedID)
	result, err := db.Exec(`UPDATE operations SET retain_until=? WHERE operation_id IN (?,?,?)`,
		time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), createID, activeID, closedID)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 3 {
		t.Fatalf("backdated %d operations, want 3: %v", n, err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM operations
			WHERE operation_id IN (?,?) AND status='expired' AND outcome_json=''`, createID, closedID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("scrubbed %d operations, want create and closed claim", n)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if readClaim(activeID) != before {
		t.Fatal("active claim outcome changed")
	}
	replay := h.RunCLI("--json", "issue", "create", "--project", "demo", "--scope-kind", "project",
		"--title", "Original", "--operation-id", createID, "--allow-duplicate")
	if replay.Code == 0 || !strings.Contains(replay.Stderr, "idempotency_conflict") ||
		!strings.Contains(replay.Stderr, "expired") || !strings.Contains(replay.Stderr, created) {
		t.Fatalf("create replay exit %d: %s", replay.Code, replay.Stderr)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM issues WHERE title='Original'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("original issues = %d, want 1: %v", count, err)
	}
}
