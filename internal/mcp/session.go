package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/lifecycle"
)

// ConfigureSession enables durable handles only for an explicitly named
// conversation. Anonymous servers never open the session directory.
func (s *Server) ConfigureSession(socket string) error {
	s.store, s.leases = nil, newLeaseHandles()
	store, err := lifecycle.NewMCPStore(socket)
	if err != nil || store == nil {
		return err
	}
	records, err := store.ListSession()
	if err != nil {
		if !errors.Is(err, lifecycle.ErrSkippedRecords) {
			return err
		}
		fmt.Fprintln(os.Stderr, "dibs-mcp: warning: skipped unreadable session records")
	}
	for _, r := range records {
		s.leases.track(r)
	}
	s.store = store
	return nil
}

func (s *Server) claimStored(ctx context.Context, id string, req *core.ClaimRequest, replayable bool) (claimToolResult, error) {
	session, err := s.store.Begin(ctx, s.client, id)
	if err != nil {
		return claimToolResult{}, err
	}
	defer session.End()
	if session.Record.State == lifecycle.ClaimPending && !replayable {
		// Report the durable operation instead of the newly generated ID.
		req.OperationID = session.Record.PendingOpID
		return claimToolResult{}, fmt.Errorf("retry claim_issue with operation_id %s and the original arguments", req.OperationID)
	}
	claim, err := session.ClaimWithHandle(ctx, s.client, *req, newHandle())
	s.leases.remember(claim.LeaseToken)
	if err != nil {
		return claimToolResult{}, err
	}
	r := session.Record
	s.leases.track(r)
	if r.LeaseHandle == "" || r.AttemptID != claim.AttemptID || r.LeaseToken != claim.LeaseToken {
		return claimToolResult{}, errors.New("claim does not match this session handle")
	}
	// Operation receipts survive release and may predate a heartbeat.
	if replayable {
		_, live, err := s.client.GetIssue(ctx, r.IssueID)
		if err != nil {
			return claimToolResult{}, err
		}
		if live == nil || live.AttemptID != r.AttemptID || live.LeaseGeneration != r.LeaseGeneration {
			s.leases.forget(r.IssueID)
			return claimToolResult{}, errors.Join(&client.ClientError{Code: core.ErrLeaseExpired, Message: "claim receipt no longer matches an active lease"}, session.Finish(nil))
		}
		if live.ExpiresAt != r.ExpiresAt {
			if err := session.Refresh(r.IssueVersion, live.ExpiresAt); err != nil {
				return claimToolResult{}, err
			}
		}
	}
	return claimResult(r.LeaseHandle, claim), nil
}

// Disk is authoritative even in the original process. A sibling process
// may have released or transferred the lease since the previous call.
func (s *Server) resolveStoredHandle(ctx context.Context, id, handle string, generation int64) (*leaseHandle, error) {
	session, err := s.store.Begin(ctx, s.client, id)
	if err != nil {
		return nil, err
	}
	r := session.Record
	s.leases.track(r)
	expires, err := time.Parse(time.RFC3339, r.ExpiresAt)
	if r.State == lifecycle.Active && err == nil && !s.leases.now().Before(expires) {
		live := session.Lease
		if live == nil || live.AttemptID != r.AttemptID || live.LeaseGeneration != r.LeaseGeneration {
			s.leases.forget(r.IssueID)
			defer session.End()
			return nil, errors.Join(&client.ClientError{Code: invalidLeaseHandle, Message: "lease_handle has expired"}, session.Finish(nil))
		}
		expires, err = time.Parse(time.RFC3339, live.ExpiresAt)
		if err == nil {
			if err := session.Refresh(session.Issue.Version, live.ExpiresAt); err != nil {
				session.End()
				return nil, err
			}
		}
	}
	if r.State != lifecycle.Active || handle == "" || r.LeaseHandle != handle || err != nil || (r.IssueID != id && r.ShortID != id) {
		session.End()
		return nil, &client.ClientError{Code: invalidLeaseHandle, Message: "lease_handle is unknown or expired in this MCP session"}
	}
	if r.LeaseGeneration != generation {
		session.End()
		return nil, &client.ClientError{Code: "lease_generation_mismatch", Message: "lease_generation does not match lease_handle"}
	}
	return &leaseHandle{
		session: session, handle: handle, issueUUID: r.IssueID, shortID: r.ShortID,
		leaseToken: r.LeaseToken, leaseGeneration: generation, expiresAt: expires,
	}, nil
}

func (s *Server) finishHandle(h *leaseHandle, terminal bool, err error) error {
	if terminal && err == nil || lifecycle.Retired(err) {
		h.retired = true
		if h.session != nil {
			s.leases.forget(h.issueUUID)
			return errors.Join(err, h.session.Finish(nil))
		}
	}
	return err
}

func (s *Server) refreshHeartbeat(ctx context.Context, h *leaseHandle, resp core.HeartbeatResponse, ttl int, replayable bool) error {
	if h.session != nil {
		expiry := resp.ExpiresAt
		if replayable {
			// An exact replay can return an obsolete receipt.
			_, live, err := s.client.GetIssue(ctx, h.issueUUID)
			if err != nil {
				return err
			}
			if live == nil || live.AttemptID != h.session.Record.AttemptID || live.LeaseGeneration != h.session.Record.LeaseGeneration {
				return s.finishHandle(h, false, &client.ClientError{Code: core.ErrLeaseExpired, Message: "heartbeat no longer matches an active lease"})
			}
			if expiry != live.ExpiresAt {
				ttl = 0
			}
			expiry = live.ExpiresAt
		}
		return h.session.RefreshHeartbeat(h.session.Issue.Version, expiry, ttl)
	}
	if expiry, err := time.Parse(time.RFC3339, resp.ExpiresAt); err == nil {
		h.refresh(expiry)
		if ttl > 0 {
			h.ttlSeconds = ttl
		}
		h.lastRenewedAt = s.leases.now()
	}
	return nil
}

func (s *Server) renewNote(ctx context.Context, id string) {
	if s.store != nil {
		_ = s.store.RenewActiveSession(ctx, s.client, id, 0)
		return
	}
	s.leases.evictExpired(s.leases.now())
	for _, h := range s.leases.entries {
		if h.matches(id) {
			s.renewHandle(ctx, h)
		}
	}
}

func (s *Server) renewHandle(ctx context.Context, h *leaseHandle) {
	if h.session != nil {
		if lifecycle.Retired(h.session.RenewIfDue(ctx, s.client)) {
			s.leases.forget(h.issueUUID)
		}
		return
	}
	// Anonymous activity uses the same fences and interval without writing
	// any credential or handle to disk.
	if h.retired {
		return
	}
	r := lifecycle.Record{
		State: lifecycle.Active, IssueID: h.issueUUID,
		LeaseToken: h.leaseToken, LeaseGeneration: h.leaseGeneration,
		TTLSeconds: h.ttlSeconds, ExpiresAt: h.expiresAt.Format(time.RFC3339Nano), LastRenewedAt: h.lastRenewedAt,
	}
	if r.IssueID == "" {
		r.IssueID = h.shortID
	}
	renewed, err := r.RenewIfDue(ctx, s.client, s.leases.now())
	if lifecycle.Retired(err) {
		h.retired = true
	}
	if renewed {
		h.lastRenewedAt = r.LastRenewedAt
		h.expiresAt, _ = time.Parse(time.RFC3339, r.ExpiresAt)
	}
}
