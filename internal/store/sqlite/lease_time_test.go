package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
)

func TestLeaseClockAfterBeginTx(t *testing.T) {
	db := newTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	issue := seedClaimableIssue(t, db, "Heartbeat during lock wait")
	claim, err := ClaimIssue(ctx, db, issue.ID, "owner", 900)
	if err != nil {
		t.Fatal(err)
	}

	other := seedClaimableIssue(t, db, "Release during lock wait")
	second, err := ClaimIssue(ctx, db, other.ID, "owner", 900)
	if err != nil {
		t.Fatal(err)
	}

	// Hold the only connection until both mutations have entered BeginTx
	// and the lease has expired. Neither may act on its arrival time.
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	waiting := db.Stats().WaitCount
	heartbeat, release := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := HeartbeatLease(ctx, db, issue.ID, claim.LeaseToken, claim.LeaseGeneration, 900, time.Time{})
		heartbeat <- err
	}()
	go func() {
		release <- ReleaseLease(ctx, db, other.ID, second.LeaseToken, second.LeaseGeneration, time.Time{})
	}()
	for db.Stats().WaitCount < waiting+2 {
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(time.Millisecond)
	}
	expiry := time.Now().UTC().Truncate(time.Second).Add(time.Second)
	if _, err := conn.ExecContext(ctx, "UPDATE leases SET expires_at=? WHERE issue_id IN (?,?)", expiry.Format(time.RFC3339), issue.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Until(expiry))
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	t.Run("heartbeat", func(t *testing.T) { requireCoordinationErrorCode(t, <-heartbeat, core.ErrLeaseExpired) })
	t.Run("release", func(t *testing.T) { requireCoordinationErrorCode(t, <-release, core.ErrLeaseExpired) })
}
