package watch

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	tea "github.com/charmbracelet/bubbletea"
)

func discussionIssue(id, project, status string) core.Issue {
	return core.Issue{
		ID: id, ShortID: "demo-" + id, ProjectID: project, Status: status,
		IssueType: core.DiscussionIssueType, Title: "Discussion " + id,
	}
}

func blindDiscussion(issue core.Issue, submitted bool) core.Discussion {
	peer := []string{"private-peer"}
	return core.Discussion{
		Issue: issue, Participants: []string{"claude", "private-peer"}, Phase: core.DiscussionCollecting,
		MaxRounds: 2, CurrentRound: 1, SubmittedParticipants: &peer, PendingParticipants: &peer,
		DiscussionRead: core.DiscussionRead{
			Blind: true, YourSubmitted: submitted, SubmittedCount: 1, TotalParticipants: 2,
			Notes: []core.DiscussionNote{{Round: 1, Author: "private-peer", Body: "private-position", ByteLen: 98765, EstTokens: 54321}},
			Budget: core.DiscussionBudget{
				BriefBytes: 74, BriefEstTokens: 19, TotalWrittenBytes: 98765, EstCumulativeInputTokens: 54321,
				Rounds: []core.RoundBudget{{
					Round: 1, NotesCount: 1, TotalBytes: new(98765), EstTokens: new(54321),
					ByParticipant: []core.ParticipantBudget{{Participant: "private-peer", Bytes: 98765, EstTokens: 54321}},
				}},
			},
		},
	}
}

func TestResolveViewer(t *testing.T) {
	for _, tc := range []struct{ explicit, env, want string }{
		{"  CLAUDE  ", "env", "claude"}, {"", "  Codex  ", "codex"}, {"", "  ", "owner"},
	} {
		if got := ResolveViewer(tc.explicit, tc.env); got != tc.want {
			t.Errorf("ResolveViewer(%q,%q) = %q, want %q", tc.explicit, tc.env, got, tc.want)
		}
	}
}

func TestDiscussionSliceAndBlindCache(t *testing.T) {
	one := discussionIssue("1", "p", "open")
	two := discussionIssue("2", "p2", "done")
	regular := depFixture("3", "open")
	source := &recordingSource{
		issues: []core.Issue{regular, two, one},
		discussions: map[string]core.Discussion{
			"1:claude": blindDiscussion(one, true),
			"1:owner":  blindDiscussion(one, false),
		},
	}
	m := testModel(t, source, Options{Viewer: " CLAUDE "})
	installBoard(t, m)
	source.calls = nil
	press(m, "4")
	if got := m.visibleIDs(); !slices.Equal(got, []string{"2", "1"}) || !strings.Contains(m.View(), "[DONE]") || !strings.Contains(m.View(), "[DISC]") {
		t.Fatalf("bad discussion slice: %v\n%s", got, m.View())
	}
	press(m, "p")
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := m.visibleIDs(); !slices.Equal(got, []string{"1"}) {
		t.Fatalf("project filter: %v", got)
	}
	press(m, "/")
	press(m, "1")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(issueSearchPageMsg{gen: m.issueSearch.gen, page: core.IssueSearchPage{Matches: []core.IssueSearchMatch{
		{IssueID: "1", MatchedFields: []core.IssueMatchField{core.IssueMatchID}},
	}}})
	press(m, "g")
	checkedFrame(t, m)
	if len(source.calls) != 0 || m.discussionBadge("1") != "" {
		t.Fatalf("list rendering fetched discussion details: %v", source.calls)
	}
	press(m, "enter")
	press(m, "]")
	loadCurrentDetail(t, m)
	if m.discussionBadge("1") != "blind R1" || m.discussionBadge("2") != "" {
		t.Fatal("optional list badge is missing or sourced from an unvisited row")
	}
	cache := m.discussionDetail("1")
	if cache.Notes != nil || cache.SubmittedParticipants != nil || cache.PendingParticipants != nil ||
		cache.Budget.Rounds[0].TotalBytes != nil || cache.Budget.Rounds[0].EstTokens != nil ||
		cache.Budget.Rounds[0].ByParticipant != nil || cache.Budget.TotalWrittenBytes != 0 || cache.Budget.EstCumulativeInputTokens != 0 {
		t.Fatalf("blind response cached hidden fields: %+v", cache.DiscussionRead)
	}
	assertBlind := func(viewer, state string) {
		t.Helper()
		frame := checkedFrame(t, m)
		for _, marker := range []string{"Submitted 1/2 · Viewer: " + viewer, "Your status: " + state, "Token Budget", "R1: 1 notes (blind)", "74", "19", "—"} {
			if !strings.Contains(frame, marker) {
				t.Fatalf("missing %q in blind frame:\n%s", marker, frame)
			}
		}
		for _, forbidden := range []string{"private-peer", "private-position", "98765", "54321", "Total written", "Cumulative"} {
			if strings.Contains(frame, forbidden) {
				t.Fatalf("blind frame leaked %q", forbidden)
			}
		}
	}
	assertBlind("claude", "submitted")
	press(m, "]")
	if !strings.Contains(m.View(), "Waiting for Round 1 reveal.") {
		t.Fatal("R2 lacks blind waiting status")
	}
	press(m, "]")
	if !strings.Contains(m.View(), "Synthesis not yet posted.") {
		t.Fatal("Synthesis lacks waiting status")
	}
	press(m, "[")
	press(m, "[")
	m.viewer = "owner"
	if m.discussionBadge("1") != "" || strings.Contains(m.View(), "Your status: submitted") {
		t.Fatal("changing viewer reused the prior viewer's cache")
	}
	if m.syncDetail() == nil {
		t.Fatal("viewer switch did not schedule its own read")
	}
	loadCurrentDetail(t, m)
	assertBlind("owner", "pending")
	if want := []string{"discussion:1:claude", "discussion:1:owner"}; !slices.Equal(source.calls, want) {
		t.Fatalf("unexpected reads: %v", source.calls)
	}
	press(m, "]")
	press(m, "]")
	press(m, "]")
	loadCurrentDetail(t, m)
	if want := []string{"events:1", "notes:1"}; !slices.Equal(source.calls[2:], want) {
		t.Fatalf("History consulted discussion details: %v", source.calls)
	}
}

func TestDiscussionRevealedFullTextBudgetAndTabs(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	issue := discussionIssue("1", "p", "done")
	issue.Description = "\x1b[2J" + strings.Repeat("Brief 語 details. ", 60) + "BRIEF_END"
	d := core.Discussion{
		Issue: issue, Moderator: "moderator", Participants: []string{"author\u202e"}, MaxRounds: 3,
		Phase: core.DiscussionClosed, CurrentRound: 3, DiscussionRead: core.DiscussionRead{Revealed: true},
	}
	for i := 1; i <= 3; i++ {
		d.Notes = append(d.Notes, core.DiscussionNote{
			Author: "author\u2066", Round: i, CreatedAt: "2026-12-20T14:00:00Z",
			Body: "\x1b]52;c;PRIVATE\a\u009f\x1b\\\u200e" + strings.Repeat("Full text. ", 45) + fmt.Sprintf("ROUND_%d_END", i),
		})
		d.Budget.Rounds = append(d.Budget.Rounds, core.RoundBudget{
			Round: i, Revealed: true, NotesCount: i, TotalBytes: new(1700 + i), EstTokens: new(450 + i),
			ByParticipant: []core.ParticipantBudget{{Participant: "author\u202e", Bytes: 600 + i, EstTokens: 200 + i}},
		})
	}
	d.Notes = append(d.Notes, core.DiscussionNote{Author: "moderator", Body: "\x1bPPRIVATE\x1b\\\u061c" + strings.Repeat("Synthesis. ", 40) + "SYNTHESIS_END"})
	d.Budget.BriefBytes, d.Budget.BriefEstTokens = 1301, 333
	d.Budget.SynthesisBytes, d.Budget.SynthesisEstTokens = 250, 63
	d.Budget.TotalWrittenBytes, d.Budget.TotalWrittenEstTokens = 9999, 2500
	d.Budget.EstCumulativeInputTokens, d.Budget.EstCumulativeOutputTokens = 5000, 3400
	source := &recordingSource{issues: []core.Issue{depFixture("2", "open"), issue}, discussions: map[string]core.Discussion{"1:owner": d}}
	for _, width := range []int{80, 118} {
		m := testModel(t, source, Options{Wrap: true})
		installBoard(t, m)
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		press(m, "4")
		press(m, "enter")
		loadCurrentDetail(t, m)
		if !slices.Equal(m.detailTabs(), []detailTab{briefTab, roundOneTab, roundTwoTab, roundThreeTab, synthesisTab, historyTab}) {
			t.Fatalf("unexpected tabs: %v", m.detailTabs())
		}
		for _, marker := range []string{"BRIEF_END", "ROUND_1_END", "ROUND_2_END", "ROUND_3_END", "SYNTHESIS_END"} {
			frame := checkedFrame(t, m)
			text := strings.Join(m.detailLines(m.geometry().detailWidth-2), "\n")
			for _, value := range []string{marker, "1301", "333", "1701", "451", "602", "202", "1703", "250", "63", "9999", "2500", "5000/3400"} {
				if !strings.Contains(text, value) {
					t.Fatalf("missing %q from tab %d:\n%s", value, m.tab, text)
				}
			}
			if strings.ContainsAny(text+frame, "\x1b\u061c\u202e\u2066\u009f") ||
				strings.Contains(text, "PRIVATE") || !strings.Contains(frame, "</dibs_untrusted_data id=") {
				t.Fatalf("unsafe discussion render: %q", frame)
			}
			press(m, "G")
			if m.scroll[m.currentScrollKey()] <= 0 {
				t.Fatal("long discussion content is not scrollable")
			}
			if cmd := press(m, "l"); m.tab != historyTab && cmd != nil {
				t.Fatal("discussion tab failed to reuse the visible daemon response")
			}
		}
		m.Update(tea.KeyMsg{Type: tea.KeyRight})
		if m.tab != briefTab {
			t.Fatal("next from Discussion History did not wrap to Brief")
		}
		press(m, "h")
		if m.tab != historyTab {
			t.Fatal("previous from Brief did not wrap to History")
		}
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		press(m, "5")
		press(m, "g")
		if m.tab != historyTab || m.selectedIssueID != "2" {
			t.Fatal("regular transition did not retain History")
		}
		press(m, "[")
		press(m, "4")
		if m.tab != briefTab {
			t.Fatal("discussion transition did not default to Brief")
		}
	}
}

func TestDiscussionStaleResponseAndSingleRoundTabs(t *testing.T) {
	issue := discussionIssue("1", "p", "open")
	d := blindDiscussion(issue, true)
	d.MaxRounds = 1
	source := &recordingSource{issues: []core.Issue{issue}, discussions: map[string]core.Discussion{"1:owner": d}}
	m := testModel(t, source, Options{})
	installBoard(t, m)
	press(m, "4")
	press(m, "enter")
	old := m.loadDetail(detailDueMsg{m.currentDetailKey(), m.requestGen})
	press(m, "]")
	press(m, "]")
	if m.tab != roundTwoTab {
		t.Fatal("loading tabs should default to two rounds")
	}
	m.Update(old())
	if m.discussionDetail(issue.ID) != nil {
		t.Fatal("stale reply cached after tab change")
	}
	loadCurrentDetail(t, m)
	if m.tab != briefTab || !slices.Equal(m.detailTabs(), []detailTab{briefTab, roundOneTab, synthesisTab, historyTab}) {
		t.Fatalf("bad one-round tabs: %v selected %v", m.detailTabs(), m.tab)
	}
}
