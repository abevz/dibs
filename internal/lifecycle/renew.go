package lifecycle

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
	"github.com/google/uuid"
)

type RenewalClient interface {
	ControlStatus(context.Context, core.ControlStatusRequest) (core.ControlStatus, error)
	HeartbeatLeaseStatus(context.Context, string, core.HeartbeatRequest) (core.HeartbeatResponse, error)
}

func renewInterval() time.Duration {
	d, err := time.ParseDuration(os.Getenv("DIBS_RENEW_MIN_INTERVAL"))
	if err != nil || d <= 0 {
		return time.Minute
	}
	return d
}

// RenewIfDue runs only on activity. The caller owns serialization and storage.
func (r *Record) RenewIfDue(ctx context.Context, c RenewalClient, now time.Time) (bool, error) {
	if r.State != Active {
		return false, nil
	}
	expiry, err := time.Parse(time.RFC3339, r.ExpiresAt)
	if err != nil {
		return false, errors.New("invalid lease expiry")
	}
	if !now.Before(expiry) {
		return false, &client.ClientError{Code: core.ErrLeaseExpired, Message: "session lease expired"}
	}
	last := r.LastRenewedAt
	if last.IsZero() {
		last = r.UpdatedAt // Records written before renewal tracking.
	}
	if now.Sub(last) < renewInterval() {
		return false, nil
	}
	ttl := r.TTLSeconds
	if ttl <= 0 && r.LastClaim != nil {
		ttl = r.LastClaim.TTLSeconds
	}
	// A heartbeat can succeed with a stop signal. Check first so a known
	// stop never extends the lease while work is winding down.
	status, err := c.ControlStatus(ctx, core.ControlStatusRequest{
		IssueID: r.IssueID, LeaseToken: r.LeaseToken, LeaseGeneration: r.LeaseGeneration,
	})
	if err != nil {
		if isClientCode(err, core.ErrControlStopped) {
			return false, errors.Join(err, errRetired)
		}
		return false, err
	}
	if status.Control == core.ControlStop {
		return false, errStop
	}
	resp, err := c.HeartbeatLeaseStatus(ctx, r.IssueID, core.HeartbeatRequest{
		LeaseToken: r.LeaseToken, LeaseGeneration: r.LeaseGeneration,
		TTLSeconds: ttl, OperationID: uuid.NewString(),
	})
	if err != nil {
		if isClientCode(err, core.ErrControlStopped) {
			return false, errStop
		}
		return false, err
	}
	if resp.Control == core.ControlStop {
		return false, errStop
	}
	until, err := time.Parse(time.RFC3339, resp.ExpiresAt)
	if err != nil || !until.After(now) {
		return false, errors.New("invalid renewed lease expiry")
	}
	r.LastRenewedAt, r.ExpiresAt = now.UTC(), resp.ExpiresAt
	return true, nil
}

var (
	errStop    = errors.New("operator stop pending")
	errRetired = errors.New("attempt retired")
)

func isClientCode(err error, code string) bool {
	var e *client.ClientError
	return errors.As(err, &e) && e.Code == code
}

// Retired distinguishes a fenced-out or already-retired attempt from a
// pending stop, which refuses renewal but keeps credentials for handoff.
func Retired(err error) bool {
	return errors.Is(err, errRetired) || isClientCode(err, core.ErrLeaseExpired)
}

// RenewIfDue must run under the session lock, including the daemon call.
func (s *Session) RenewIfDue(ctx context.Context, c RenewalClient) error {
	r := s.Record
	renewed, err := r.RenewIfDue(ctx, c, time.Now())
	if Retired(err) {
		return errors.Join(err, s.Finish(nil))
	}
	if err != nil || !renewed {
		return err
	}
	return s.save(r)
}

// RenewActiveSession filters by either issue alias and optionally by fence.
// An empty issue selects the current session's active claims.
func (s Store) RenewActiveSession(ctx context.Context, c RenewalClient, issue string, generation int64) error {
	if validID(issue) {
		r, err := s.Load(issue)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		return s.renewRecord(ctx, c, r, generation)
	}
	records, err := s.ListSession()
	for _, r := range records {
		if issue != "" && issue != r.ShortID {
			continue
		}
		err = errors.Join(err, s.renewRecord(ctx, c, r, generation))
	}
	return err
}

func (s Store) renewRecord(ctx context.Context, c RenewalClient, snapshot Record, generation int64) error {
	if snapshot.State != Active || generation != 0 && generation != snapshot.LeaseGeneration {
		return nil
	}
	// Skip the exclusive lock for frequent hooks within the quiet interval.
	if expiry, err := time.Parse(time.RFC3339, snapshot.ExpiresAt); err == nil && time.Now().Before(expiry) && time.Since(snapshot.LastRenewedAt) < renewInterval() {
		return nil
	}
	lock, err := s.Lock(snapshot.IssueID)
	if err != nil {
		return err
	}
	defer lock.Close()
	r, err := s.Load(snapshot.IssueID)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.State != Active || r.AttemptID != snapshot.AttemptID {
		return nil
	}
	session := Session{Store: s, Record: r, Issue: core.Issue{ID: r.IssueID, ShortID: r.ShortID}}
	return session.RenewIfDue(ctx, c)
}
