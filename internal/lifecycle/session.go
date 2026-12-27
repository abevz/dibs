package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

type State string

const (
	ClaimPending        State = "claim_pending"
	Active              State = "active"
	FinalizationPending State = "finalization_pending"
	Finished            State = "finished"
)

// Record contains capabilities. Never serialize it to a public response.
type Record struct {
	Version         int                `json:"version"`
	State           State              `json:"state"`
	CoordinatorID   string             `json:"coordinator_id"`
	SessionKey      string             `json:"session_key"`
	IssueID         string             `json:"issue_id"`
	ShortID         string             `json:"short_id"`
	Holder          string             `json:"holder"`
	AttemptID       string             `json:"attempt_id"`
	LeaseToken      string             `json:"lease_token"`
	LeaseGeneration int64              `json:"lease_generation"`
	ExpiresAt       string             `json:"expires_at"`
	IssueVersion    int                `json:"issue_version"`
	PendingOpID     string             `json:"pending_op_id,omitempty"`
	PendingOpKind   string             `json:"pending_op_kind,omitempty"`
	PendingRequest  json.RawMessage    `json:"pending_request,omitempty"`
	LastClaim       *core.ClaimRequest `json:"last_claim,omitempty"`
	LeaseHandle     string             `json:"lease_handle,omitempty"`
	LastRenewedAt   time.Time          `json:"last_renewed_at,omitempty,omitzero"`
	TTLSeconds      int                `json:"ttl_seconds,omitempty"`
	UpdatedAt       time.Time          `json:"updated_at"`
	Transfer        *Transfer          `json:"transfer,omitempty"`
}

// Transfer identifies one audited move, including the original actor and
// reason, across a crash on either side of the session directory rename.
type Transfer struct {
	To     string `json:"to"`
	At     string `json:"at"`
	Actor  string `json:"actor"`
	Reason string `json:"reason"`
}

func (r Record) valid() bool {
	pending := r.PendingOpID != "" && len(r.PendingRequest) > 0
	switch r.State {
	case ClaimPending:
		return pending && r.PendingOpKind == "claim" && r.LeaseToken == ""
	case Active, FinalizationPending:
		if r.LeaseToken == "" || r.LeaseGeneration <= 0 || r.AttemptID == "" || r.ExpiresAt == "" || r.IssueVersion <= 0 {
			return false
		}
		if r.State == FinalizationPending {
			return pending && (r.PendingOpKind == "close" || r.PendingOpKind == "handoff" || r.PendingOpKind == "release")
		}
	case Finished:
	default:
		return false
	}
	return r.PendingOpKind == "" && r.PendingOpID == "" && len(r.PendingRequest) == 0
}

func (r Record) matchesLease(lease *core.IssueLease) bool {
	return lease != nil && r.AttemptID == lease.AttemptID && r.LeaseGeneration == lease.LeaseGeneration
}

func (r Record) pendingError() error {
	return fmt.Errorf("retry pending %s with the original arguments (operation_id: %s)", r.PendingOpKind, r.PendingOpID)
}

type Session struct {
	Store  Store
	Issue  core.Issue
	Lease  *core.IssueLease
	Record Record
	lock   *os.File
}

type Reader interface {
	GetIssue(context.Context, string) (core.Issue, *core.IssueLease, error)
}

// Begin resolves aliases before locking. Hold the lock through the response
// and its durable transition, then call End.
func (s Store) Begin(ctx context.Context, c Reader, id string) (*Session, error) {
	issue, lease, err := c.GetIssue(ctx, id)
	if err != nil {
		return nil, err
	}
	lock, err := s.Lock(issue.ID)
	if err != nil {
		return nil, err
	}
	r, err := s.Load(issue.ID)
	if err == nil && r.State == Finished {
		err = s.Delete(issue.ID)
		r = Record{}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		lock.Close()
		return nil, err
	}
	// An older alias lookup may predate another process's claim. Never
	// discard that credential on the strength of the pre-lock snapshot.
	if r.State == ClaimPending || r.State == FinalizationPending || (r.State == Active && !r.matchesLease(lease)) {
		issue, lease, err = c.GetIssue(ctx, issue.ID)
		if err != nil {
			lock.Close()
			return nil, err
		}
	}
	return &Session{Store: s, Issue: issue, Lease: lease, Record: r, lock: lock}, nil
}

func (s *Session) End() {
	if s != nil {
		s.lock.Close()
	}
}

func (s *Session) save(r Record) error {
	r.Version, r.CoordinatorID, r.SessionKey, r.UpdatedAt = 1, s.Store.CoordinatorID, s.Store.SessionKey, time.Now().UTC()
	if err := s.Store.Save(r); err != nil {
		return fmt.Errorf("save session lease: %w", err)
	}
	s.Record = r
	return nil
}

// ClaimRequest restores the entire original fingerprint, including inferred
// caller metadata. Explicit retries of a confirmed claim are read-only locally.
func (s *Session) ClaimRequest(retry bool, op string) (*core.ClaimRequest, error) {
	r := s.Record
	switch r.State {
	case ClaimPending:
		var req core.ClaimRequest
		if json.Unmarshal(r.PendingRequest, &req) != nil || req.OperationID != r.PendingOpID {
			return nil, errors.New("invalid pending claim")
		}
		if op != "" && op != req.OperationID {
			if !retry && s.Lease == nil {
				return nil, nil // Explicit new operation replaces the journal on save.
			}
			return nil, r.pendingError()
		}
		return &req, nil
	case FinalizationPending:
		// Leave the journal available for exact finalization replay until
		// the next claim durably replaces it.
		if !retry && op != r.PendingOpID && !r.matchesLease(s.Lease) {
			return nil, nil
		}
		return nil, r.pendingError()
	case Active:
		if r.LastClaim != nil && (retry || op == r.LastClaim.OperationID) {
			return r.LastClaim, nil
		}
	}
	return nil, nil
}

type Claimer interface {
	Reader
	ClaimIssueWithRequest(context.Context, string, core.ClaimRequest) (core.ClaimResponse, error)
}

func (s *Session) Claim(ctx context.Context, c Claimer, req core.ClaimRequest) (core.ClaimResponse, error) {
	return s.ClaimWithHandle(ctx, c, req, "")
}

// ClaimWithHandle commits the opaque handle and credential together.
func (s *Session) ClaimWithHandle(ctx context.Context, c Claimer, req core.ClaimRequest, handle string) (core.ClaimResponse, error) {
	var empty core.ClaimResponse
	saved, err := s.ClaimRequest(false, req.OperationID)
	if err != nil {
		return empty, err
	}
	if saved != nil {
		if handle != "" && *saved != req {
			if s.Record.State == ClaimPending {
				return empty, s.Record.pendingError()
			}
			return empty, errors.New("retry claim with the original arguments")
		}
		req = *saved
		if s.Record.State == Active {
			return c.ClaimIssueWithRequest(ctx, s.Issue.ID, req)
		}
	} else {
		if s.Record.State == Active {
			// Refresh under the lock before replacing an expired or retired record.
			_, live, err := c.GetIssue(ctx, s.Issue.ID)
			if err != nil {
				return empty, err
			}
			if s.Record.matchesLease(live) {
				return empty, &client.ClientError{Code: core.ErrLeaseHeld, Message: "this session already holds the lease"}
			}
		}
		if req.OperationID == "" {
			req.OperationID = uuid.NewString()
		}
		data, err := json.Marshal(req)
		if err != nil {
			return empty, err
		}
		r := Record{
			State: ClaimPending, IssueID: s.Issue.ID, ShortID: s.Issue.ShortID,
			Holder: req.Holder, IssueVersion: s.Issue.Version,
			PendingOpID: req.OperationID, PendingOpKind: "claim", PendingRequest: data,
		}
		if err := s.save(r); err != nil {
			return empty, err
		}
	}
	resp, err := c.ClaimIssueWithRequest(ctx, s.Issue.ID, req)
	if err != nil {
		var rejection *client.ClientError
		if errors.As(err, &rejection) {
			return empty, errors.Join(err, s.Store.Delete(s.Issue.ID))
		}
		return empty, fmt.Errorf("claim outcome is unconfirmed, retry dibs issue claim %s: %w", s.Issue.ShortID, err)
	}
	r := s.Record
	r.State, r.LastClaim = Active, &req
	r.PendingOpKind, r.PendingOpID, r.PendingRequest = "", "", nil
	r.LeaseToken, r.LeaseGeneration, r.AttemptID = resp.LeaseToken, resp.LeaseGeneration, resp.AttemptID
	r.ExpiresAt, r.IssueVersion = resp.ExpiresAt, resp.Version
	r.LeaseHandle, r.TTLSeconds, r.LastRenewedAt = handle, req.TTLSeconds, time.Now().UTC()
	if r.TTLSeconds <= 0 {
		r.TTLSeconds = 3600
	} // The daemon default for omitted TTLs.
	return resp, s.save(r)
}

func (s *Session) candidates() ([]string, error) {
	records, err := s.Store.ListByIssue(s.Issue.ID)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, r := range records {
		if r.SessionKey != s.Store.SessionKey && r.State == Active {
			keys = append(keys, r.SessionKey)
		}
	}
	slices.Sort(keys)
	return keys, nil
}

func (s *Session) Credentials(kind string, generation int64) (string, int64, error) {
	r := s.Record
	// Metadata edits on an unleased issue need no credentials. Keep a
	// retired record until the daemon confirms the unleased update.
	if kind == "update" && s.Lease == nil && generation == 0 {
		return "", 0, nil
	}
	switch r.State {
	case ClaimPending:
		return "", 0, r.pendingError()
	case FinalizationPending:
		if r.PendingOpKind != kind {
			return "", 0, r.pendingError()
		}
	case Active:
		if s.Lease != nil && r.AttemptID != s.Lease.AttemptID {
			return "", 0, s.missingLease()
		}
	default:
		return "", 0, s.missingLease()
	}
	if generation != 0 && generation != r.LeaseGeneration {
		return "", 0, errors.New("--lease-generation does not match the session lease")
	}
	return r.LeaseToken, r.LeaseGeneration, nil
}

func (s *Session) missingLease() error {
	keys, err := s.candidates()
	if err != nil {
		return err
	}
	if len(keys) > 0 {
		return fmt.Errorf("lease in sessions %v, use dibs issue adopt %s --reason <why>", keys, s.Issue.ShortID)
	}
	return errors.New("no lease in this session, claim the issue first")
}

// Version preserves explicit CAS choices. A replay uses the pre-commit
// version, even if the latest GET now describes a closed issue.
func (s *Session) Version(explicit int) (int, error) {
	if explicit != 0 {
		return explicit, nil
	}
	if s.Record.State == FinalizationPending && s.Record.PendingOpKind == "close" {
		var req core.CloseIssueRequest
		if json.Unmarshal(s.Record.PendingRequest, &req) != nil || req.ExpectedVersion == 0 {
			return 0, errors.New("invalid pending close")
		}
		return req.ExpectedVersion, nil
	}
	if s.Issue.Version <= 0 {
		return 0, errors.New("missing current issue version")
	}
	return s.Issue.Version, nil
}

func (s *Session) Refresh(version int, expiry string) error {
	return s.RefreshHeartbeat(version, expiry, 0)
}

// RefreshHeartbeat saves the effective TTL without changing the claim replay fingerprint.
func (s *Session) RefreshHeartbeat(version int, expiry string, ttl int) error {
	if s == nil || s.Record.State == "" {
		return nil
	}
	r := s.Record
	if r.State != Active {
		return errors.New("no active lease to refresh")
	}
	r.IssueVersion = max(version, r.IssueVersion)
	if r.LastRenewedAt.IsZero() {
		r.LastRenewedAt = r.UpdatedAt
	}
	if expiry != "" {
		r.ExpiresAt, r.LastRenewedAt = expiry, time.Now().UTC()
		if ttl > 0 {
			r.TTLSeconds = ttl
		}
	}
	return s.save(r)
}

// PrepareFinal persists the exact request before sending. A different note,
// resolution or explicit operation cannot silently replace an ambiguous one.
func (s *Session) PrepareFinal(request any) error {
	if s == nil {
		return nil
	}
	var kind string
	var op *string
	switch req := request.(type) {
	case *core.CloseIssueRequest:
		kind, op = "close", &req.OperationID
	case *core.HandoffRequest:
		kind, op = "handoff", &req.OperationID
	case *core.ReleaseRequest:
		kind, op = "release", &req.OperationID
	default:
		return errors.New("invalid finalization request")
	}
	r := s.Record
	if r.State == FinalizationPending {
		if *op == "" {
			*op = r.PendingOpID
		}
		if closeReq, ok := request.(*core.CloseIssueRequest); ok {
			var saved core.CloseIssueRequest
			if err := json.Unmarshal(r.PendingRequest, &saved); err != nil {
				return errors.New("invalid pending close")
			}
			closeReq.Actor = saved.Actor
		}
		data, err := json.Marshal(request)
		if err != nil || kind != r.PendingOpKind || *op != r.PendingOpID || !bytes.Equal(data, r.PendingRequest) {
			return r.pendingError()
		}
		return nil
	}
	if r.State != Active {
		return errors.New("no active session lease")
	}
	if *op == "" {
		*op = uuid.NewString()
	}
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	r.State, r.PendingOpID, r.PendingOpKind, r.PendingRequest = FinalizationPending, *op, kind, data
	return s.save(r)
}

func (s *Session) Finish(err error) error {
	if s == nil {
		return err
	}
	r := s.Record
	if err != nil {
		var rejection *client.ClientError
		if !errors.As(err, &rejection) {
			return fmt.Errorf("%s outcome is unconfirmed, retry with the same arguments: %w", r.PendingOpKind, err)
		}
		r.State, r.PendingOpKind, r.PendingOpID, r.PendingRequest = Active, "", "", nil
		return errors.Join(err, s.save(r))
	}
	if err := s.save(Record{State: Finished, IssueID: s.Issue.ID, ShortID: s.Issue.ShortID}); err != nil {
		return err
	}
	return s.Store.Delete(s.Issue.ID)
}

type Auditor interface {
	Reader
	CreateNote(context.Context, string, string, string) (core.Note, error)
	ListNotes(context.Context, string) ([]core.Note, error)
}

func (s *Session) Adopt(ctx context.Context, c Auditor, from, actor, reason string) (string, error) {
	if strings.TrimSpace(reason) == "" || strings.TrimSpace(actor) == "" {
		return "", errors.New("adoption requires actor and --reason")
	}
	if s.Record.State != "" && !(s.Record.State == Active && s.Lease != nil && s.Record.AttemptID != s.Lease.AttemptID) {
		return "", errors.New("this session already has a lease record")
	}
	keys, err := s.candidates()
	if err != nil {
		return "", err
	}
	if from == "" && len(keys) == 1 {
		from = keys[0]
	}
	if !slices.Contains(keys, from) {
		return "", fmt.Errorf("select one active lease with --from-session, candidates: %v", keys)
	}
	source := s.Store
	source.SessionKey = from
	r, err := source.Load(s.Issue.ID)
	if err != nil {
		return "", err
	}
	issue, live, err := c.GetIssue(ctx, s.Issue.ID)
	if err != nil {
		return "", err
	}
	if live == nil || live.LeaseGeneration != r.LeaseGeneration || live.AttemptID != r.AttemptID || live.Holder != r.Holder {
		return "", errors.New("source lease is no longer live")
	}
	// A note has no server-side idempotency key. Persist the full request
	// before posting, then reconcile an uncertain reply against the audit.
	retry := r.Transfer != nil && r.Transfer.To == s.Store.SessionKey
	if retry {
		if r.Transfer.Actor != actor || r.Transfer.Reason != reason {
			return "", errors.New("retry adoption with the original actor and reason")
		}
	} else {
		r.Transfer = &Transfer{To: s.Store.SessionKey, At: time.Now().UTC().Format(time.RFC3339Nano), Actor: actor, Reason: reason}
	}
	note := fmt.Sprintf("Lease adoption requested by %s at %s: from_session=%s -> to_session=%s, lease_generation=%d, reason=%s", actor, r.Transfer.At, from, r.Transfer.To, r.LeaseGeneration, reason)
	if strings.Contains(note, r.LeaseToken) || (r.LastClaim != nil && strings.Contains(note, r.LastClaim.OperationID)) {
		return "", errors.New("audit note contains private credentials")
	}
	src, err := source.sessionDir(r.IssueID, false)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := s.Store.sessionDir(r.IssueID, true)
	if err != nil {
		return "", err
	}
	defer dst.Close()
	r.IssueVersion, r.ExpiresAt = issue.Version, live.ExpiresAt
	if err = source.Save(r); err != nil {
		return "", err
	}
	recorded := false
	if retry {
		notes, err := c.ListNotes(ctx, r.IssueID)
		if err != nil {
			return "", err
		}
		recorded = slices.ContainsFunc(notes, func(n core.Note) bool { return n.Author == actor && n.Body == note })
	}
	if !recorded {
		if _, err = c.CreateNote(ctx, r.IssueID, actor, note); err != nil {
			var rejection *client.ClientError
			if errors.As(err, &rejection) && rejection.Code == core.ErrValidationFailed {
				r.Transfer = nil
				return "", errors.Join(err, source.Save(r))
			}
			return "", err
		}
	}
	name := r.IssueID + ".json"
	if err = unix.Renameat(int(src.Fd()), name, int(dst.Fd()), name); err != nil {
		return "", err
	}
	if err = errors.Join(dst.Sync(), src.Sync()); err != nil {
		return "", err
	}
	r.SessionKey, r.Transfer, r.LeaseHandle = s.Store.SessionKey, nil, ""
	return from, s.save(r)
}
