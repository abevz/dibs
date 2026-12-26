package e2e

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestExpiredLeaseUpdate(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	var claim struct {
		Token      string    `json:"lease_token"`
		Generation int       `json:"lease_generation"`
		ExpiresAt  time.Time `json:"expires_at"`
		Version    int
	}
	h.RunCLIJSON(&claim, "issue", "claim", id, "--ttl", "1")
	if claim.Token == "" || claim.Generation < 1 || claim.ExpiresAt.IsZero() || time.Until(claim.ExpiresAt) > time.Second {
		t.Fatal("invalid one-second claim")
	}
	time.Sleep(time.Until(claim.ExpiresAt))
	stale := h.RunCLIWithEnv([]string{"DIBS_LEASE_TOKEN=" + claim.Token}, "--json", "issue", "update", id,
		"--title", "Stale edit", "--lease-generation", strconv.Itoa(claim.Generation))
	if stale.Code != 4 || !strings.Contains(stale.Stderr, `"code":"lease_expired"`) {
		t.Fatalf("stale update exit %d: %s", stale.Code, stale.Stderr)
	}

	h.RunCLI("issue", "update", id, "--title", "New title").RequireSuccess(t)
	got := h.issue(id)
	if got.Issue.Title != "New title" || got.Issue.Status != "open" || got.Issue.Version != claim.Version+1 || got.Lease != nil {
		t.Fatalf("unexpected issue after expiry: %+v", got.Issue)
	}
	h.claim(id)
}

func TestHandoffOnNextClaim(t *testing.T) {
	t.Parallel()
	const want = "HANDOFF: Resume with integration tests"
	for _, note := range []string{"Resume with integration tests", want} {
		t.Run(note, func(t *testing.T) {
			h, id := seeded(t)
			env := h.claim(id)
			h.RunCLIWithEnv(env, "issue", "handoff", id, "--note", note).RequireSuccess(t)
			var next struct {
				LastHandoff *struct{ Body string } `json:"last_handoff"`
			}
			h.RunCLIJSON(&next, "issue", "claim", id)
			if next.LastHandoff == nil || next.LastHandoff.Body != want {
				t.Fatalf("next claim last_handoff = %+v, want %q", next.LastHandoff, want)
			}
		})
	}
}
