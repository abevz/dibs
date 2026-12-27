package lifecycle

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
)

type coordinator struct {
	version  int
	lease    *core.IssueLease
	claim    func(core.ClaimRequest) (core.ClaimResponse, error)
	audit    string
	auditErr error
}

func (c *coordinator) GetIssue(context.Context, string) (core.Issue, *core.IssueLease, error) {
	return core.Issue{ID: testID, ShortID: "demo-1", Version: c.version}, c.lease, nil
}
func (c *coordinator) ClaimIssueWithRequest(_ context.Context, id string, req core.ClaimRequest) (core.ClaimResponse, error) {
	if id != testID {
		return core.ClaimResponse{}, errors.New("noncanonical claim")
	}
	return c.claim(req)
}
func (c *coordinator) CreateNote(_ context.Context, id, author, body string) (core.Note, error) {
	c.audit = body
	return core.Note{}, c.auditErr
}
func (c *coordinator) ListNotes(context.Context, string) ([]core.Note, error) { return nil, nil }

func begin(t *testing.T, store Store, c *coordinator) *Session {
	t.Helper()
	session, err := store.Begin(t.Context(), c, "demo-1")
	if err != nil {
		t.Fatal(err)
	}
	return session
}
func TestPendingReplay(t *testing.T) {
	store := testStore(t)
	c := &coordinator{version: 4}
	ctx := t.Context()
	s := begin(t, store, c)
	var original core.ClaimRequest
	c.claim = func(req core.ClaimRequest) (core.ClaimResponse, error) {
		pending, err := store.Load(testID)
		if err != nil || pending.State != ClaimPending || pending.PendingOpID != req.OperationID || req.OperationID == "" {
			t.Fatal("missing durable claim before send")
		}
		if original.OperationID == "" {
			original = req
			return core.ClaimResponse{}, context.DeadlineExceeded
		}
		if req != original {
			t.Fatal("changed claim fingerprint")
		}
		return core.ClaimResponse{LeaseToken: "private", AttemptID: "attempt", LeaseGeneration: 1, ExpiresAt: "2099-01-01T00:00:00Z", Version: 5}, nil
	}
	if _, err := s.Claim(ctx, c, core.ClaimRequest{Holder: "first", TTLSeconds: 120, SessionID: "original", WorktreePath: "/example"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	s.End()
	s = begin(t, store, c)
	if _, err := s.Claim(ctx, c, core.ClaimRequest{Holder: "changed"}); err != nil {
		t.Fatal(err)
	}
	if r, err := store.Load(testID); err != nil || r.State != Active || r.PendingOpID != "" || r.IssueVersion != 5 {
		t.Fatal("claim not activated", err)
	}
	if err := s.Refresh(6, "2099-02-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	s.End()
	c.version = 7
	s = begin(t, store, c)
	if _, _, err := s.Credentials("close", 2); err == nil {
		t.Fatal("wrong generation accepted")
	}
	if v, err := s.Version(3); err != nil || v != 3 {
		t.Fatal("explicit CAS overwritten")
	}
	if s.Record.IssueVersion != 6 || s.Record.ExpiresAt != "2099-02-01T00:00:00Z" {
		t.Fatal("failed refresh")
	}
	version, err := s.Version(0)
	if err != nil || version != 7 {
		t.Fatal("used stale cached version")
	}
	req := core.CloseIssueRequest{Resolution: "done", Note: "Checked", Actor: "first", ExpectedVersion: version, LeaseToken: s.Record.LeaseToken, LeaseGeneration: s.Record.LeaseGeneration}
	if err = s.PrepareFinal(&req); err != nil {
		t.Fatal(err)
	}
	if err = s.Finish(context.DeadlineExceeded); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	s.End()
	c.version = 8
	s = begin(t, store, c)
	defer s.End()
	if s.Record.State != FinalizationPending || s.Record.PendingOpID != req.OperationID || req.OperationID == "" {
		t.Fatal("lost pending close")
	}
	if _, _, err = s.Credentials("release", 0); err == nil {
		t.Fatal("allowed conflicting action")
	}
	replay := req
	replay.Actor, replay.OperationID = "second", ""
	replay.ExpectedVersion, err = s.Version(0)
	if err != nil || replay.ExpectedVersion != 7 {
		t.Fatal("close CAS changed")
	}
	replay.Note = "different"
	if err = s.PrepareFinal(&replay); err == nil {
		t.Fatal("accepted changed arguments")
	}
	replay.Note = req.Note
	if err = s.PrepareFinal(&replay); err != nil || replay.OperationID != req.OperationID || replay.Actor != req.Actor {
		t.Fatal("failed exact replay", err)
	}
	if err = s.Finish(nil); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Load(testID); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("retained finished lease")
	}
}

func TestRejectedMutation(t *testing.T) {
	store := testStore(t)
	rejected := &client.ClientError{Code: core.ErrConflict}
	c := &coordinator{version: 1, claim: func(core.ClaimRequest) (core.ClaimResponse, error) { return core.ClaimResponse{}, rejected }}
	s := begin(t, store, c)
	if _, err := s.Claim(t.Context(), c, core.ClaimRequest{Holder: "test"}); !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	s.End()
	if _, err := store.Load(testID); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rejected claim retained")
	}
	if err := store.Save(activeRecord()); err != nil {
		t.Fatal(err)
	}
	s = begin(t, store, c)
	defer s.End()
	req := core.ReleaseRequest{LeaseToken: s.Record.LeaseToken, LeaseGeneration: s.Record.LeaseGeneration}
	if err := s.PrepareFinal(&req); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(rejected); !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	if r, err := store.Load(testID); err != nil || r.State != Active || r.PendingOpID != "" {
		t.Fatal("typed rejection stranded lease")
	}
}

func TestAdopt(t *testing.T) {
	src := testStore(t)
	dst := src
	dst.SessionKey = "new"
	r := activeRecord()
	r.LeaseHandle = "lh_0123456789abcdef0123456789abcdef"
	c := &coordinator{version: 6, lease: &core.IssueLease{Holder: r.Holder, LeaseGeneration: 4, AttemptID: r.AttemptID, ExpiresAt: r.ExpiresAt}}
	s := begin(t, dst, c)
	defer s.End()
	adopt := func(from, reason string) error {
		_, err := s.Adopt(t.Context(), c, from, "owner", reason)
		return err
	}
	if err := adopt("", "why"); err == nil || !strings.Contains(err.Error(), "[]") {
		t.Fatal("missing empty candidates")
	}
	for _, key := range []string{"one", "two"} {
		src.SessionKey = key
		if err := src.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := adopt("", "why"); err == nil || !strings.Contains(err.Error(), "[one two]") {
		t.Fatal("ambiguous candidates")
	}
	if err := adopt("two", "why"); err == nil || c.audit != "" {
		t.Fatal("adopted stale generation")
	}
	c.lease.LeaseGeneration = r.LeaseGeneration
	for _, reason := range []string{" ", r.LeaseToken} {
		if err := adopt("two", reason); err == nil || c.audit != "" {
			t.Fatal("unsafe note")
		}
	}
	c.auditErr = errors.New("audit unavailable")
	if err := adopt("two", "why"); !errors.Is(err, c.auditErr) {
		t.Fatal(err)
	}
	if _, err := src.Load(testID); err != nil {
		t.Fatal("lost source on audit failure")
	}
	if _, err := dst.Load(testID); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("copied without audit")
	}
	c.auditErr = nil
	if err := adopt("two", "why"); err != nil {
		t.Fatal(err)
	}
	if _, err := src.Load(testID); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("retained source")
	}
	if got, err := dst.Load(testID); err != nil || got.SessionKey != "new" || got.LeaseHandle != "" || got.IssueVersion != 6 || got.LeaseToken != r.LeaseToken {
		t.Fatal("wrong adopted record", err)
	}
}
