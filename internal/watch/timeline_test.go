package watch

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func historyEvent(at int, kind, payload string) core.Event {
	return core.Event{
		ID: fmt.Sprintf("event-%d", at), Sequence: int64(at), EventType: kind,
		Actor: "codex", CreatedAt: testNow.Add(time.Duration(at) * time.Second).Format(time.RFC3339),
		PayloadJSON: payload,
	}
}

func TestBuildTimelineExplicitAttemptsAndCorrections(t *testing.T) {
	claimed := historyEvent(1, "issue_claimed", `{"attempt_id":"attempt-2","lease_generation":2}`)
	released := historyEvent(8, "issue_released", `{"lease_generation":2,"heartbeat_count":3,"end_reason":"handoff"}`)
	released.Superseded = true
	released.SupersededBy = []core.Correction{{EventID: "event-correct", Reason: "corrected reason", Body: "corrected body"}}
	closed := historyEvent(9, "issue_closed", `{"attempt_id":"attempt-2","lease_generation":2,"heartbeat_count":3}`)
	unknown := historyEvent(10, "custom_future_event\x1b[2J", `{}`)
	noID := historyEvent(3, "lease_expired", `{}`)
	events := []core.Event{
		unknown, released, noID, claimed, closed,
		historyEvent(4, "lease_heartbeat", `{"lease_generation":2}`),
		historyEvent(5, "lease_heartbeat", `{"lease_generation":2}`),
	}
	note := core.Note{ID: "note", Body: "HANDOFF: line one\nline two", CreatedAt: testNow.Add(6 * time.Second).Format(time.RFC3339), Superseded: true}
	items := BuildTimeline(events, []core.Note{note}, core.Issue{})
	var order []string
	var heartbeatCount int
	var attemptHeadCount int
	for _, item := range items {
		order = append(order, item.ID)
		heartbeatCount += item.Heartbeats
		if item.AttemptHead {
			attemptHeadCount++
		}
	}
	if heartbeatCount != 3 || attemptHeadCount != 1 || !slices.Equal(order, []string{"event-1", "event-3", "note", "event-8", "event-9", "event-10"}) {
		t.Fatalf("unexpected timeline: %+v", items)
	}
	if items[1].Attempt != "" || items[3].Attempt != items[0].Attempt ||
		items[3].Body != "handoff" || !strings.Contains(items[3].Correction, "event-correct") ||
		items[2].Body != note.Body || items[2].Correction != "[corrected]" || items[5].Kind != "custom_future_event" {
		t.Fatalf("lost lifecycle identity, correction, note, or unknown event: %+v", items)
	}
	conflicting := append(events, historyEvent(11, "issue_claimed", `{"attempt_id":"conflict","lease_generation":2}`))
	for _, item := range BuildTimeline(conflicting, nil, core.Issue{}) {
		if item.Attempt != "" {
			t.Fatalf("conflicting payload entered an attempt: %+v", item)
		}
	}
	explicitOnly := BuildTimeline([]core.Event{
		historyEvent(1, "heartbeat", `{"lease_generation":5}`),
		historyEvent(2, "heartbeat", `{"lease_generation":5}`),
	}, nil, core.Issue{})
	if len(explicitOnly) != 1 || explicitOnly[0].Heartbeats != 2 {
		t.Fatalf("explicit-only heartbeat count incorrect: %+v", explicitOnly)
	}
}

func TestWatchHistoryBlindDiscussion(t *testing.T) {
	source := &recordingSource{issues: []core.Issue{{
		ID: "i", ShortID: "demo-1", Status: "open", IssueType: core.DiscussionIssueType,
	}}}
	event := historyEvent(1, "discussion_note_added", `{"kind":"position","round":1}`)
	event.Actor = "blind_participant"
	source.events = []core.Event{event}
	m := testModel(t, source, Options{Wrap: true})
	installBoard(t, m)
	press(m, "5")
	press(m, "enter")
	press(m, "]")
	source.calls = nil
	loadCurrentDetail(t, m)
	if !slices.Equal(source.calls, []string{"events:i", "notes:i"}) {
		t.Fatalf("unexpected discussion History calls: %v", source.calls)
	}
	assertBlind := func(frame string) {
		t.Helper()
		if !strings.Contains(frame, "Discussion submission recorded") {
			t.Fatalf("missing anonymous event: %q", frame)
		}
		for _, private := range []string{"blind_participant", "peer-name", "peer-body", "987654", "246914", "byte_len", "est_tokens", "position"} {
			if strings.Contains(frame, private) {
				t.Fatalf("leaked %q in %s", private, frame)
			}
		}
	}
	assertBlind(checkedFrame(t, m))
	// Defense in depth if a future generic read accidentally includes private
	// fields or notes. The production fixture above follows the current API.
	source.events[0].Actor = "peer-name"
	source.events[0].PayloadJSON = `{"kind":"position","round":1,"body":"peer-body","byte_len":987654,"est_tokens":246914}`
	source.notes = []core.Note{{Author: "peer-name", Body: "peer-body"}}
	m.data.invalidate(nil)
	loadCurrentDetail(t, m)
	assertBlind(checkedFrame(t, m))
}

func TestWatchFullOverviewAndHistoryScroll(t *testing.T) {
	issue := core.Issue{ID: "i", ShortID: "demo-1", Status: "in_progress", ProjectID: "p", Priority: 2,
		Title: "Watch issue", Assignee: "writer", Holder: "codex", LeasePID: 31415, LeaseHost: "worker",
		LeaseExpiresAt: testNow.Add(time.Hour).Format(time.RFC3339), IssueType: "task", Version: 6,
		CreatedAt: testNow.Add(-time.Hour).Format(time.RFC3339), UpdatedAt: testNow.Format(time.RFC3339),
		Tags: []string{"area/cli"}, DispatchBlock: &core.DispatchBlock{Summary: "paused for review"},
	}
	issue.Description = strings.Repeat("Long description with 語🧪 and words. ", 30) + "DESCRIPTION_END"
	issue.AcceptanceCriteria = strings.Repeat("Full acceptance criteria. ", 30) + "ACCEPTANCE_END"
	issue.LastHandoff = &core.Note{Body: "HANDOFF: " + strings.Repeat("More handoff required. ", 30) + "HANDOFF_END"}
	source := &recordingSource{issues: []core.Issue{issue}}
	var noteEnds []string
	for i := range 9 {
		end := fmt.Sprintf("NOTE_END_%d", i)
		noteEnds = append(noteEnds, end)
		source.notes = append(source.notes, core.Note{
			ID: end, CreatedAt: testNow.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			Body: strings.Repeat("Complete note body. ", i+8) + end,
		})
	}
	m := testModel(t, source, Options{})
	installBoard(t, m)
	press(m, "enter")
	loadCurrentDetail(t, m)
	scan := func() string {
		t.Helper()
		press(m, "g")
		initial := checkedFrame(t, m)
		if !strings.Contains(initial, "↓ more") {
			t.Fatal("no scroll cue for long detail")
		}
		all := initial
		for i := 0; i < m.maxDetailOffset(); i++ {
			press(m, "j")
			all += "\n" + checkedFrame(t, m)
		}
		press(m, "G")
		if m.scroll[m.currentScrollKey()] != m.maxDetailOffset() {
			t.Fatal("bottom was not reachable")
		}
		return ansi.Strip(all)
	}
	overview := scan()
	for _, marker := range []string{"DESCRIPTION_END", "ACCEPTANCE_END", "HANDOFF_END", "31415@worker",
		"paused for review", "area/cli", "Version: 6", "Active lease TTL", "Assignee: writer", "Holder: codex"} {
		if !strings.Contains(overview, marker) {
			t.Errorf("missing Overview marker %q", marker)
		}
	}
	if cmd := press(m, "]"); cmd == nil {
		t.Fatal("History was not loaded lazily")
	}
	loadCurrentDetail(t, m)
	history := scan()
	for _, end := range noteEnds {
		if !strings.Contains(history, end) {
			t.Errorf("full note missing: %s", end)
		}
	}
	press(m, "[")
	if m.scroll[m.currentScrollKey()] == 0 {
		t.Fatal("tab switch reset Overview offset")
	}
	m.Update(tea.WindowSizeMsg{Width: 118, Height: 40})
	if m.scroll[m.currentScrollKey()] > m.maxDetailOffset() {
		t.Fatal("resize failed to clamp scroll")
	}
	press(m, "g")
	m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if m.scroll[m.currentScrollKey()] <= 1 {
		t.Fatal("page scroll didn't advance")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	if m.scroll[m.currentScrollKey()] != 0 {
		t.Fatal("Ctrl+u didn't return one page")
	}
}
