package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/lifecycle"
	"github.com/google/uuid"
)

const (
	defaultLeaseHandleCapacity = 1024
	recentLeaseTokenCapacity   = 32
	invalidLeaseHandle         = "invalid_lease_handle"
)

type leaseHandle struct {
	handle, issueUUID, shortID, leaseToken string
	leaseGeneration                        int64
	expiresAt, createdAt, lastRenewedAt    time.Time
	ttlSeconds                             int
	session                                *lifecycle.Session
	retired                                bool
}

func (h *leaseHandle) matches(issueID string) bool {
	return issueID != "" && (h.issueUUID == issueID || h.shortID == issueID)
}

func (h *leaseHandle) backfill(issueUUID, shortID string) {
	if h.issueUUID == "" {
		h.issueUUID = issueUUID
	}
	if h.shortID == "" {
		h.shortID = shortID
	}
}

func (h *leaseHandle) refresh(expiresAt time.Time) {
	if expiresAt.After(h.expiresAt) {
		h.expiresAt = expiresAt
	}
}

// Run dispatches one request at a time. This state belongs to one Server.
type leaseHandles struct {
	entries  map[string]*leaseHandle
	recent   []string
	stored   map[string]string
	capacity int
	now      func() time.Time
}

func newLeaseHandles() leaseHandles {
	return leaseHandles{
		entries: make(map[string]*leaseHandle), capacity: defaultLeaseHandleCapacity, now: time.Now,
	}
}

// Keep active credentials separate from the bounded history for redaction.
// This index is never consulted for authentication.
func (s *leaseHandles) track(r lifecycle.Record) {
	if r.LeaseToken == "" {
		return
	}
	if s.stored == nil {
		s.stored = make(map[string]string)
	}
	if old := s.stored[r.IssueID]; old != r.LeaseToken {
		s.remember(old)
	}
	s.stored[r.IssueID] = r.LeaseToken
}

func (s *leaseHandles) forget(id string) {
	s.remember(s.stored[id])
	delete(s.stored, id)
}

func (s *leaseHandles) remember(token string) {
	if token == "" || slices.Contains(s.recent, token) {
		return
	}
	if len(s.recent) == recentLeaseTokenCapacity {
		s.recent = slices.Delete(s.recent, 0, 1)
	}
	s.recent = append(s.recent, token)
}

func (s *leaseHandles) evict(handle string) {
	s.remember(s.entries[handle].leaseToken)
	delete(s.entries, handle)
}

func (s *leaseHandles) evictExpired(now time.Time) {
	for handle, entry := range s.entries {
		if !entry.expiresAt.IsZero() && now.After(entry.expiresAt) {
			s.evict(handle)
		}
	}
}

func newHandle() string {
	var raw [16]byte
	rand.Read(raw[:])
	return "lh_" + hex.EncodeToString(raw[:])
}

func (s *leaseHandles) put(entry leaseHandle) (string, error) {
	now := s.now()
	s.evictExpired(now)
	for _, old := range s.entries {
		if old.leaseToken == entry.leaseToken && old.leaseGeneration == entry.leaseGeneration &&
			(old.matches(entry.issueUUID) || old.matches(entry.shortID)) {
			old.backfill(entry.issueUUID, entry.shortID)
			old.refresh(entry.expiresAt)
			return old.handle, nil
		}
	}
	entry.handle = newHandle()
	entry.lastRenewedAt = now
	if _, exists := s.entries[entry.handle]; exists {
		return "", fmt.Errorf("could not allocate a unique lease handle")
	}
	entry.createdAt = now
	if len(s.entries) >= s.capacity {
		var oldest *leaseHandle
		for _, candidate := range s.entries {
			if oldest == nil || candidate.expiresAt.Before(oldest.expiresAt) ||
				(candidate.expiresAt.Equal(oldest.expiresAt) && candidate.createdAt.Before(oldest.createdAt)) {
				oldest = candidate
			}
		}
		s.evict(oldest.handle)
	}
	s.entries[entry.handle] = &entry
	return entry.handle, nil
}

func (s *Server) resolveLeaseHandle(ctx context.Context, issueID, handle string, generation int64) (*leaseHandle, error) {
	if generation <= 0 {
		return nil, fmt.Errorf("lease_generation is required")
	}
	if s.store != nil {
		return s.resolveStoredHandle(ctx, issueID, handle, generation)
	}
	s.leases.evictExpired(s.leases.now())
	entry := s.leases.entries[handle]
	if entry == nil {
		return nil, &client.ClientError{Code: invalidLeaseHandle, Message: "lease_handle is unknown or expired in this MCP session"}
	}
	if !entry.matches(issueID) && (entry.issueUUID == "" || entry.shortID == "") {
		issue, _, err := s.client.GetIssue(ctx, issueID)
		if err == nil && (issueID == issue.ID || issueID == issue.ShortID) &&
			(entry.matches(issue.ID) || entry.matches(issue.ShortID)) {
			entry.backfill(issue.ID, issue.ShortID)
		}
	}
	if !entry.matches(issueID) {
		return nil, &client.ClientError{Code: invalidLeaseHandle, Message: "lease_handle does not belong to this issue"}
	}
	if entry.leaseGeneration > 0 && entry.leaseGeneration != generation {
		return nil, &client.ClientError{Code: "lease_generation_mismatch", Message: "lease_generation does not match lease_handle"}
	}
	return entry, nil
}

type claimToolResult struct {
	LeaseHandle     string          `json:"lease_handle"`
	LeaseGeneration int64           `json:"lease_generation"`
	ExpiresAt       string          `json:"expires_at"`
	AttemptID       string          `json:"attempt_id"`
	Version         int             `json:"version"`
	WorktreeID      string          `json:"worktree_id,omitempty"`
	Evidence        []core.Evidence `json:"evidence,omitempty"`
	LastHandoff     *core.Note      `json:"last_handoff,omitempty"`
}

func (s *Server) claimHandle(ctx context.Context, issueID string, claim core.ClaimResponse, ttl int) (claimToolResult, error) {
	entry := leaseHandle{ttlSeconds: ttl}
	if claim.LeaseToken == "" {
		return claimToolResult{}, fmt.Errorf("daemon claim returned no lease credential")
	}
	entry.leaseToken, entry.leaseGeneration = claim.LeaseToken, claim.LeaseGeneration
	if claim.ExpiresAt != "" {
		expiresAt, err := time.Parse(time.RFC3339, claim.ExpiresAt)
		if err != nil {
			s.leases.remember(claim.LeaseToken)
			return claimToolResult{}, fmt.Errorf("daemon claim returned an invalid lease expiry")
		}
		entry.expiresAt = expiresAt
	}
	if issue, lease, err := s.client.GetIssue(ctx, issueID); err == nil && (issueID == issue.ID || issueID == issue.ShortID) {
		entry.backfill(issue.ID, issue.ShortID)
		// The claim receipt is historical on replay. A matching live lease
		// may already have been heartbeated by the previous session.
		if lease != nil && lease.LeaseGeneration == claim.LeaseGeneration && lease.AttemptID == claim.AttemptID {
			if expiry, err := time.Parse(time.RFC3339, lease.ExpiresAt); err == nil {
				entry.refresh(expiry)
			}
		}
	}
	if !entry.matches(issueID) {
		if _, err := uuid.Parse(issueID); err == nil {
			entry.issueUUID = issueID
		} else {
			entry.shortID = issueID
		}
	}
	handle, err := s.leases.put(entry)
	if err != nil {
		s.leases.remember(claim.LeaseToken)
		return claimToolResult{}, err
	}
	return claimResult(handle, claim), nil
}

func claimResult(handle string, claim core.ClaimResponse) claimToolResult {
	return claimToolResult{
		LeaseHandle: handle, LeaseGeneration: claim.LeaseGeneration, ExpiresAt: claim.ExpiresAt,
		AttemptID: claim.AttemptID, Version: claim.Version, WorktreeID: claim.WorktreeID,
		Evidence: claim.Evidence, LastHandoff: claim.LastHandoff,
	}
}

func (s *leaseHandles) tokens() []string {
	set := make(map[string]struct{}, len(s.entries)+len(s.recent))
	for _, entry := range s.entries {
		set[entry.leaseToken] = struct{}{}
	}
	for _, token := range s.stored {
		set[token] = struct{}{}
	}
	for _, token := range s.recent {
		set[token] = struct{}{}
	}
	return slices.Collect(maps.Keys(set))
}

func (s *leaseHandles) redactor() *strings.Replacer {
	tokens := s.tokens()
	sort.Slice(tokens, func(i, j int) bool {
		if len(tokens[i]) != len(tokens[j]) {
			return len(tokens[i]) > len(tokens[j])
		}
		return tokens[i] < tokens[j]
	})
	pairs := make([]string, 0, 2*len(tokens))
	for _, token := range tokens {
		pairs = append(pairs, token, "[REDACTED]")
	}
	return strings.NewReplacer(pairs...)
}
