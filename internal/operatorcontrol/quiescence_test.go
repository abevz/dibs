package operatorcontrol

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
)

func TestAttemptActivityIsBoundedToIssueAndGeneration(t *testing.T) {
	ctx := t.Context()
	cache := NewCache(filepath.Join(t.TempDir(), "control"), "/scratch/activities.sock")
	ids := []string{"afc-193", issueTarget.ID}
	const generation = 9
	assertRunning := func(ids []string, generation int64, want ...string) []ActiveWork {
		t.Helper()
		quiescent, running, err := cache.CheckSafePoint(ctx, ids, generation)
		if err != nil || quiescent != (len(want) == 0) || len(running) != len(want) {
			t.Fatalf("quiescent=%v work=%+v err=%v, want IDs %v", quiescent, running, err, want)
		}
		for i, id := range want {
			if running[i].ID != id {
				t.Fatalf("activity = %+v, want %v", running, want)
			}
		}
		return running
	}
	start := func(work ActiveWork) {
		t.Helper()
		if err := cache.StartWork(ctx, ids, generation, work); err != nil {
			t.Fatal(err)
		}
	}
	assertRunning(ids, generation)
	command := ActiveWork{ID: "tool-123", Kind: BackgroundCommand, Detail: "Bash"}
	start(command)
	initial := assertRunning(ids[1:], generation, command.ID)[0]
	if at, err := time.Parse(time.RFC3339, initial.StartedAt); err != nil || at.Location() != time.UTC {
		t.Fatalf("activity timestamp is not RFC 3339 UTC: %q", initial.StartedAt)
	}
	start(command)
	if got := assertRunning(ids[:1], generation, command.ID)[0]; got != initial {
		t.Fatalf("start replay changed item: %+v", got)
	}
	start(ActiveWork{ID: "agent-123", Kind: Subagent})
	assertRunning(ids, generation+1)
	assertRunning([]string{"afc-194"}, generation)
	assertRunning(ids, generation, "tool-123", "agent-123")
	if err := cache.ReplaceWorkID(ctx, ids[:1], generation, "tool-123", "job-456"); err != nil {
		t.Fatal(err)
	}
	after := assertRunning(ids[1:], generation, "job-456", "agent-123")
	if after[0].StartedAt != initial.StartedAt || after[0].Detail != initial.Detail {
		t.Fatalf("re-keyed activity changed data: %+v", after[0])
	}
	for _, id := range []string{"tool-123", "job-456", "agent-123", "agent-123"} {
		if err := cache.StopWork(ctx, ids[1:], generation, id); err != nil {
			t.Fatal(err)
		}
	}
	assertRunning(ids[:1], generation)
	start(command)
	if err := cache.ClearWork(ctx, ids[1:], generation); err != nil {
		t.Fatal(err)
	}
	assertRunning(ids[:1], generation)
}

func TestActivityLimitsFailClosedAndFormattingIsDeterministic(t *testing.T) {
	cache := NewCache(filepath.Join(t.TempDir(), "control"), "/scratch/activities.sock")
	ctx := t.Context()
	ids := []string{"afc-1"}
	for i := 0; i < maxActiveWork; i++ {
		if err := cache.StartWork(ctx, ids, 1, ActiveWork{ID: fmt.Sprintf("job-%03d", i), Kind: BackgroundCommand}); err != nil {
			t.Fatal(err)
		}
	}
	if err := cache.StartWork(ctx, ids, 1, ActiveWork{ID: "extra", Kind: Subagent}); err == nil {
		t.Fatal("activity capacity was not enforced")
	}
	q, work, err := cache.CheckSafePoint(ctx, ids, 1)
	if err != nil || q || len(work) != maxActiveWork+1 {
		t.Fatalf("overflow should block safe point: %v %d %v", q, len(work), err)
	}
	for i := 0; i < maxActiveWork; i++ {
		if err := cache.StopWork(ctx, ids, 1, fmt.Sprintf("job-%03d", i)); err != nil {
			t.Fatal(err)
		}
	}
	q, work, err = cache.CheckSafePoint(ctx, ids, 1)
	if err != nil || q || len(work) != 1 || work[0].ID != overflowWorkID {
		t.Fatalf("overflow was lost when bounded records stopped: %v %v %v", q, work, err)
	}
	if err := cache.ClearWork(ctx, ids, 1); err != nil {
		t.Fatal(err)
	}
	a, b := ActiveWork{ID: "sub-1", Kind: Subagent}, ActiveWork{ID: "cmd-1", Kind: BackgroundCommand}
	input := []ActiveWork{a, b}
	msg := FormatNotQuiescentError(input).Error()
	if msg != FormatNotQuiescentError([]ActiveWork{b, a}).Error() || !reflect.DeepEqual(input, []ActiveWork{a, b}) ||
		!strings.Contains(msg, `2 active work item(s): background_command "cmd-1", subagent "sub-1"`) ||
		!strings.Contains(msg, "dibs hooks activity stop/clear") {
		t.Fatalf("activity error is not deterministic: %q", msg)
	}
}

func TestSerialGateRequiresSharedSafePointToAcknowledgeStop(t *testing.T) {
	gate, req, c := fixture(t)
	ctx := t.Context()
	ids := []string{"afc-193", req.IssueID}
	for _, work := range []ActiveWork{{ID: "job", Kind: BackgroundCommand}, {ID: "agent", Kind: Subagent}} {
		if err := gate.Cache.StartWork(ctx, ids, req.LeaseGeneration, work); err != nil {
			t.Fatal(err)
		}
	}
	c.next.ControlSignal = signal(issueTarget, core.ControlStop, 12)
	c.ack.State = "pending"
	for _, id := range []string{"job", "agent"} {
		decision := gate.Check(ctx, req, true)
		if !decision.Denied || !strings.Contains(decision.Message, "stop pending") || c.lastAck.Quiescent {
			t.Fatalf("serial gate acknowledged active work: %+v / %+v", decision, c.lastAck)
		}
		if err := gate.Cache.StopWork(ctx, ids[:1], req.LeaseGeneration, id); err != nil {
			t.Fatal(err)
		}
	}
	c.ack.State = "stopped"
	decision := gate.Check(ctx, req, true)
	if !decision.Denied || !strings.Contains(decision.Message, "handed off and released") || !c.lastAck.Quiescent {
		t.Fatalf("quiescent serial gate did not acknowledge stop: %+v / %+v", decision, c.lastAck)
	}
}
