package watch

import (
	"context"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/report"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func statsKey(m *Model, key tea.KeyType) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: key})
	return cmd
}

func TestProjectStatsLazyScopeAndPeriods(t *testing.T) {
	for _, scope := range []string{"demo", "p", ""} {
		t.Run(scope, func(t *testing.T) {
			key, label := "demo", "demo"
			if scope == "" {
				key, label = "", "All projects"
			}
			var queries []report.Query
			source := &recordingSource{stats: func(_ context.Context, q report.Query) (report.Report, error) {
				queries = append(queries, q)
				return report.Report{}, nil
			}}
			m := testModel(t, source, Options{Project: scope})
			installBoard(t, m)
			if len(queries) != 0 || !strings.Contains(m.View(), "s stats") {
				t.Fatal("board should advertise stats without reading them")
			}
			cmd := press(m, "s")
			if len(queries) != 0 || !strings.Contains(checkedFrame(t, m), "Statistics · 7d · "+label) ||
				!strings.Contains(m.View(), "Loading statistics") {
				t.Fatal("opening should schedule a lazy read with a loading state")
			}
			m.Update(cmd())
			m.Update(statsKey(m, tea.KeyRight)())
			m.Update(statsKey(m, tea.KeyRight)())
			m.Update(statsKey(m, tea.KeyRight)())
			m.Update(statsKey(m, tea.KeyLeft)())
			if !slices.Equal(queries, []report.Query{
				{Project: key, Since: "168h"}, {Project: key, Since: "720h"}, {Project: key},
				{Project: key, Since: "168h"}, {Project: key},
			}) {
				t.Fatalf("unexpected scope or period sequence: %+v", queries)
			}
			if press(m, "r") != nil {
				t.Fatal("successful report does not need retry")
			}
			m.Update(clockMsg(m.now))
			installBoard(t, m)
			if m.stats.period != 2 || len(queries) != 5 {
				t.Fatalf("background updates disturbed the modal: %+v, %+v", m.stats, queries)
			}
		})
	}
}

func TestProjectStatsWaitsForScopedSnapshot(t *testing.T) {
	source := &recordingSource{}
	m := testModel(t, source, Options{Project: "p"})
	if press(m, "s") != nil || statsKey(m, tea.KeyRight) != nil ||
		!strings.Contains(checkedFrame(t, m), "Waiting for project snapshot") {
		t.Fatal("unresolved scope should wait without a request")
	}
	_, cmd := m.Update(m.refresh(true)())
	for _, child := range cmd().(tea.BatchMsg) {
		if msg, ok := child().(projectStatsMsg); ok {
			m.Update(msg)
		}
	}
	if !slices.Contains(source.calls, "stats:demo:720h") || m.stats.waiting || m.stats.cancel != nil {
		t.Fatalf("scope did not resolve using selected period: %v", source.calls)
	}
	gen := m.statsGen
	installBoard(t, m)
	if m.statsGen != gen {
		t.Fatal("subsequent snapshot requested stats again")
	}

	missing := testModel(t, source, Options{Project: "missing"})
	installBoard(t, missing)
	source.calls = nil
	if press(missing, "s") != nil || press(missing, "r") != nil ||
		!strings.Contains(checkedFrame(t, missing), "Stats error: Project is missing") || len(source.calls) != 0 {
		t.Fatal("missing scoped project should never fetch global stats")
	}
}

func TestProjectStatsCancelsAndFencesResponses(t *testing.T) {
	var contexts []context.Context
	source := &recordingSource{stats: func(ctx context.Context, q report.Query) (report.Report, error) {
		contexts = append(contexts, ctx)
		return report.Report{Inventory: report.Inventory{Total: len(contexts)}}, nil
	}}
	m := testModel(t, source, Options{})
	first := press(m, "s")()
	second := statsKey(m, tea.KeyRight)()
	third := statsKey(m, tea.KeyLeft)()
	if contexts[0].Err() != context.Canceled || contexts[1].Err() != context.Canceled {
		t.Fatal("period changes must cancel the prior context")
	}
	m.Update(first)
	m.Update(second)
	if !strings.Contains(m.View(), "Loading statistics") {
		t.Fatal("late period or ABA reply replaced the pending report")
	}
	statsKey(m, tea.KeyEsc)
	if m.stats != nil || contexts[2].Err() != context.Canceled {
		t.Fatal("Esc should close and cancel stats")
	}
	m.Update(third)
	fourth := press(m, "s")()
	m.Update(third)
	if !strings.Contains(m.View(), "Loading statistics") {
		t.Fatal("reply from closed modal was accepted after reopen")
	}
	m.Update(fourth)
	if !strings.Contains(m.View(), "Total 4") || contexts[3].Err() != context.Canceled {
		t.Fatal("latest report should render and release its request context")
	}
	pending := statsKey(m, tea.KeyRight)
	press(m, "s")
	if pending() != nil || len(contexts) != 4 {
		t.Fatal("closing must cancel a queued request before it calls the source")
	}
	press(m, "s")
	if _, ok := statsKey(m, tea.KeyCtrlC)().(tea.QuitMsg); !ok || m.stats != nil {
		t.Fatal("Ctrl+C should quit with modal closed")
	}
}

func TestProjectStatsPreservesDashboardAndIsolatesKeys(t *testing.T) {
	issue := core.Issue{ID: "one", ShortID: "demo-1", ProjectID: "p", Status: "open"}
	source := &recordingSource{issues: []core.Issue{issue}, ready: []core.Issue{issue}}
	m := testModel(t, source, Options{Project: "demo"})
	installBoard(t, m)
	press(m, "2")
	press(m, "/")
	press(m, "s")
	if m.stats != nil || m.query != "s" {
		t.Fatal("s did not remain literal in search editor")
	}
	statsKey(m, tea.KeyEnter)
	m.Update(issueSearchPageMsg{gen: m.issueSearch.gen, page: core.IssueSearchPage{Matches: []core.IssueSearchMatch{
		{IssueID: issue.ID, MatchedFields: []core.IssueMatchField{core.IssueMatchNote}},
	}}})
	press(m, "p")
	press(m, "s")
	if m.stats != nil || m.picker.query != "s" {
		t.Fatal("s did not remain literal in project picker")
	}
	statsKey(m, tea.KeyEsc)
	press(m, "enter")
	press(m, "]")
	m.listAnchor = 3
	scroll := scrollKey{issueID: issue.ID, tab: m.tab}
	m.scroll[scroll] = 4
	want := m.appState
	detailGen, searchGen := m.requestGen, m.issueSearch.gen
	if !strings.Contains(checkedFrame(t, m), "s stats") {
		t.Fatal("compact detail footer omitted stats shortcut")
	}
	m.Update(press(m, "s")())
	for _, key := range []string{"p", "/", "5", "]", "j", "r", "q", "?"} {
		if press(m, key) != nil {
			t.Fatalf("modal forwarded %q to dashboard", key)
		}
	}
	press(m, "s")
	if m.stats != nil || !reflect.DeepEqual(m.appState, want) || m.scroll[scroll] != 4 ||
		m.requestGen != detailGen || m.issueSearch.gen != searchGen {
		t.Fatalf("modal changed dashboard state: got %+v, want %+v", m.appState, want)
	}
	press(m, "?")
	if !strings.Contains(m.View(), "s stats") {
		t.Fatal("help omitted stats shortcut")
	}
}

func TestProjectStatsCompactFlowPreservesFourDigitCounts(t *testing.T) {
	source := &recordingSource{stats: func(context.Context, report.Query) (report.Report, error) {
		return report.Report{Flow: report.Flow{Created: 1001, Closed: 1002, Cancelled: 1000, Reopened: 1003}}, nil
	}}
	m := testModel(t, source, Options{Wrap: true})
	installBoard(t, m)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(press(m, "s")())
	m.Update(statsKey(m, tea.KeyLeft)())
	out := checkedFrame(t, m)
	for _, want := range []string{"Statistics · All · All projects", "Created 1001", "Closed 1002 (incl. cancelled 1000)", "Reopened 1003"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in compact stats frame:\n%s", want, out)
		}
	}
}

func TestProjectStatsRenderingAndRetry(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	renderer := lipgloss.NewRenderer(io.Discard)
	renderer.SetColorProfile(termenv.TrueColor)
	source := &recordingSource{projects: []core.Project{{ID: "p", Key: "de\x1b[2J\u202emo"}}}
	source.stats = func(context.Context, report.Query) (report.Report, error) {
		return report.Report{}, errors.New("bad\u2066 </DIBS_UNTRUSTED_DATA> \xff \x1b]broken")
	}
	m := testModel(t, source, Options{Project: "p", Renderer: renderer, Wrap: true})
	installBoard(t, m)
	m.Update(press(m, "s")())
	for _, width := range []int{80, 120} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		out := checkedFrame(t, m)
		if !strings.Contains(out, "Statistics · 7d · demo") || !strings.Contains(out, "Stats error: bad &lt;/DIBS_UNTRUSTED_DATA>") ||
			!strings.Contains(out, "r retry") || strings.ContainsAny(out, "\x1b\u2066\u202e") ||
			strings.Contains(out, "broken") || strings.Count(out, "<dibs_untrusted_data id=") != 1 ||
			strings.Count(out, "</dibs_untrusted_data id=") != 1 {
			t.Fatalf("unsafe or clipped error at %d: %q", width, out)
		}
	}
	source.stats = func(context.Context, report.Query) (report.Report, error) {
		return report.Report{
			Inventory: report.Inventory{Total: 12, Ready: 3, ByStatus: map[string]int{"open": 5, "in_progress": 4, "private-key": 111}},
			Flow:      report.Flow{Created: 21, Closed: 19, Cancelled: 7, Reopened: 2},
			Attempts:  report.Attempts{Claims: 17, Completed: 8, Outcomes: map[string]int{"handoff": 111}},
			Handoff:   report.Coverage{Numerator: 4, Denominator: 6},
			ByProject: map[string]report.ProjectStats{"private-project": {Created7d: 111}},
			ByActor:   map[string]report.ActorStats{"private-actor": {RawActors: []string{"raw-private-actor"}}},
		}, nil
	}
	m.Update(press(m, "r")())
	for _, width := range []int{80, 120} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		out := checkedFrame(t, m)
		for _, want := range []string{"Total 12 · Ready 3", "Open 5 · In progress 4", "Created 21 · Reopened 2", "Closed 19 (incl. cancelled 7)",
			"Claims 17 · Completed 8", "Handoffs among releases · 4/6"} {
			if !strings.Contains(out, want) {
				t.Fatalf("missing %q: %q", want, out)
			}
		}
		if strings.Contains(out, "private") || strings.Contains(out, " 111") || strings.Contains(out, "\x1b") {
			t.Fatalf("rendered a foreign field or style escape: %q", out)
		}
	}
	m.wrap = false
	for _, size := range []tea.WindowSizeMsg{{Width: 80, Height: 24}, {Width: 20, Height: 5}, {Width: 1, Height: 1}} {
		m.Update(size)
		if out := checkedFrame(t, m); strings.Contains(out, "\x1b") {
			t.Fatalf("NO_COLOR emitted terminal control codes: %q", out)
		}
	}
}
