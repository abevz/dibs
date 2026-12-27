package lifecycle

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
)

type renewalProbe struct {
	status    core.ControlStatus
	statusErr error
	reply     core.HeartbeatResponse
	err       error
	checks    int
	calls     []core.HeartbeatRequest
}

func (p *renewalProbe) ControlStatus(_ context.Context, req core.ControlStatusRequest) (core.ControlStatus, error) {
	p.checks++
	if req.IssueID != testID || req.LeaseToken != "secret" || req.LeaseGeneration != 3 {
		return core.ControlStatus{}, errors.New("wrong control fence")
	}
	return p.status, p.statusErr
}

func (p *renewalProbe) HeartbeatLeaseStatus(_ context.Context, id string, req core.HeartbeatRequest) (core.HeartbeatResponse, error) {
	if id != testID {
		return core.HeartbeatResponse{}, errors.New("wrong issue")
	}
	p.calls = append(p.calls, req)
	return p.reply, p.err
}

func TestRenewalInterval(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		env   string
		delay time.Duration
	}{
		{"", time.Minute}, {"invalid", time.Minute}, {"0s", time.Minute}, {"1s", time.Second},
	} {
		t.Run(tc.env, func(t *testing.T) {
			t.Setenv("DIBS_RENEW_MIN_INTERVAL", tc.env)
			r := activeRecord()
			r.ExpiresAt = start.Add(5 * time.Minute).Format(time.RFC3339)
			r.LastRenewedAt = start
			r.TTLSeconds = 300
			p := new(renewalProbe)
			for i := 1; i <= 2; i++ {
				due := start.Add(time.Duration(i) * tc.delay)
				p.reply.ExpiresAt = due.Add(5 * time.Minute).Format(time.RFC3339)
				if ok, err := r.RenewIfDue(t.Context(), p, due.Add(-time.Nanosecond)); ok || err != nil || p.checks != i-1 {
					t.Fatal("early renewal", err)
				}
				if ok, err := r.RenewIfDue(t.Context(), p, due); !ok || err != nil || len(p.calls) != i || r.ExpiresAt != p.reply.ExpiresAt || !r.LastRenewedAt.Equal(due) {
					t.Fatal("missing renewal", err)
				}
				req := p.calls[i-1]
				if req.OperationID == "" || req.LeaseGeneration != r.LeaseGeneration || req.LeaseToken != r.LeaseToken || req.TTLSeconds != 300 {
					t.Fatal("invalid heartbeat")
				}
			}
			if p.calls[0].OperationID == p.calls[1].OperationID {
				t.Fatal("reused operation")
			}
		})
	}
}

func TestRenewOnlyActiveAttempt(t *testing.T) {
	t.Setenv("DIBS_RENEW_MIN_INTERVAL", "1s")
	for _, name := range []string{"pending", "expired", "lease_expired", "retired_stop", "pending_stop", "stop signal", "racing stop", "offline", "active"} {
		t.Run(name, func(t *testing.T) {
			store := testStore(t)
			r := activeRecord()
			r.LastRenewedAt = time.Now().Add(-time.Minute)
			r.ExpiresAt = r.LastRenewedAt.UTC().Add(180 * time.Second).Format(time.RFC3339)
			r.LastClaim = &core.ClaimRequest{TTLSeconds: 180}
			p := &renewalProbe{reply: core.HeartbeatResponse{ExpiresAt: time.Now().UTC().Add(180 * time.Second).Format(time.RFC3339)}}
			wantCalls := 1
			removed := false
			switch name {
			case "pending":
				r.State, r.PendingOpKind, r.PendingOpID, r.PendingRequest = FinalizationPending, "close", "op", []byte("{}")
				wantCalls = 0
			case "expired":
				p.statusErr = &client.ClientError{Code: core.ErrLeaseExpired}
				r.ExpiresAt = time.Now().UTC().Format(time.RFC3339)
				wantCalls, removed = 0, true
			case "lease_expired":
				p.err = &client.ClientError{Code: core.ErrLeaseExpired}
				removed = true
			case "retired_stop":
				p.statusErr = &client.ClientError{Code: core.ErrControlStopped}
				wantCalls, removed = 0, true
			case "pending_stop":
				p.err = &client.ClientError{Code: core.ErrControlStopped}
			case "stop signal":
				p.status.Control = core.ControlStop
				wantCalls = 0
			case "racing stop":
				p.reply.Control = core.ControlStop
			case "offline":
				p.err = context.DeadlineExceeded
			}
			if err := store.Save(r); err != nil {
				t.Fatal(err)
			}
			for _, filter := range []struct {
				id    string
				fence int64
			}{{"other", 0}, {testID, 4}} {
				if err := store.RenewActiveSession(t.Context(), p, filter.id, filter.fence); err != nil || p.checks != 0 {
					t.Fatal("crossed issue or generation", err)
				}
			}
			err := store.RenewActiveSession(t.Context(), p, r.ShortID, r.LeaseGeneration)
			if (err == nil) != (name == "active" || name == "pending") || len(p.calls) != wantCalls {
				t.Fatalf("calls=%d err=%v", len(p.calls), err)
			}
			got, err := store.Load(testID)
			if removed {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatal("retained retired attempt")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if name == "active" {
				if got.ExpiresAt != p.reply.ExpiresAt || !got.LastRenewedAt.After(r.LastRenewedAt) || p.calls[0].TTLSeconds != 180 {
					t.Fatal("did not persist renewal")
				}
				if err := store.RenewActiveSession(t.Context(), p, "", 0); err != nil || len(p.calls) != 1 {
					t.Fatal("did not rate limit across reload")
				}
			} else if got.ExpiresAt != r.ExpiresAt || !got.LastRenewedAt.Equal(r.LastRenewedAt) {
				t.Fatal("fabricated a renewal")
			}
		})
	}
}

func TestExplicitConversationKeys(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	keys := []string{"CODEX_SESSION_ID", "CLAUDE_SESSION_ID", "ORCA_AGENT_SESSION_ID", "DIBS_SESSION_KEY", "DIBS_MCP_SESSION_KEY"}
	for _, key := range keys {
		t.Setenv(key, "")
	}
	if store, err := NewMCPStore("socket"); err != nil || store != nil {
		t.Fatal("anonymous store enabled")
	}
	for _, key := range keys {
		t.Setenv(key, key)
		if store, err := NewMCPStore("socket"); err != nil || store == nil || store.SessionKey != key {
			t.Fatal("wrong precedence", key, err)
		}
	}
	t.Setenv("DIBS_MCP_SESSION_KEY", "a/b")
	a, err := NewMCPStore("socket")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIBS_MCP_SESSION_KEY", a.SessionKey)
	if b, err := NewMCPStore("socket"); err != nil || b.SessionKey == a.SessionKey {
		t.Fatal("literal key aliased encoded key")
	}
}

func TestActivityPreservesExtendedLease(t *testing.T) {
	t.Setenv("DIBS_RENEW_MIN_INTERVAL", "1m")
	now := time.Now().UTC()
	for _, stale := range []bool{false, true} {
		store := testStore(t)
		r := activeRecord()
		r.LastRenewedAt, r.TTLSeconds = now.Add(-time.Hour), 3600
		extended := now.Add(4 * time.Hour).Format(time.RFC3339)
		r.ExpiresAt = extended
		p := new(renewalProbe)
		if stale {
			r.ExpiresAt = now.Add(-time.Minute).Format(time.RFC3339)
			p.status.ExpiresAt = extended
		}
		if err := store.Save(r); err != nil {
			t.Fatal(err)
		}
		if err := store.RenewActiveSession(t.Context(), p, testID, 3); err != nil {
			t.Error(err)
		}
		got, err := store.Load(testID)
		if err != nil || got.ExpiresAt != extended || got.LeaseToken != r.LeaseToken || len(p.calls) != 0 {
			t.Errorf("stale=%v: expiry=%s heartbeats=%d err=%v", stale, got.ExpiresAt, len(p.calls), err)
		}
	}
}
