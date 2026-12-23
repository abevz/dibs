package watch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/report"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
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
	for _, closeKey := range []string{"s", "esc"} {
		m.Update(press(m, "s")())
		for _, key := range []string{"p", "/", "5", "]", "j", "r", "q", "?", "G", "pgup", "k", "g", "pgdown", "enter"} {
			if press(m, key) != nil {
				t.Fatalf("modal forwarded %q to dashboard", key)
			}
		}
		press(m, closeKey)
		if m.stats != nil || !reflect.DeepEqual(m.appState, want) || m.scroll[scroll] != 4 ||
			m.requestGen != detailGen || m.issueSearch.gen != searchGen {
			t.Fatalf("modal changed dashboard state: got %+v, want %+v", m.appState, want)
		}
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
			"Claims 17 · Completed 8", "Outcomes: handoff=111", "Handoffs among releases · 4/6"} {
			if !strings.Contains(out, want) {
				t.Fatalf("missing %q: %q", want, out)
			}
		}
		if strings.Contains(out, "private") || strings.Contains(out, "PROJECT") || strings.Contains(out, "\x1b") {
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

func TestProjectStatsReportParity(t *testing.T) {
	source := &recordingSource{stats: func(context.Context, report.Query) (report.Report, error) {
		return report.Report{
			Version: "v1",
			Window:  report.Window{Since: "2026-11-20T12:00:00Z", Until: "2026-12-20T12:00:00Z"},
			Inventory: report.Inventory{Total: 12, Ready: 3, ByStatus: map[string]int{
				"open": 5, "in_progress": 1, "blocked": 1, "done": 2, "cancelled": 2, "deferred": 1,
			}},
			ByProject: map[string]report.ProjectStats{
				"busy": {Total: 9, Open: 3, Ready: 2, InProgress: 1, Blocked: 1, Done: 2, Cancelled: 1, Deferred: 1, Created7d: 1002, Closed7d: 1001},
				"beta": {Total: 1, Open: 1}, "alpha": {Total: 1, Open: 1}, "ready": {Total: 1, Open: 1, Ready: 1},
			},
			Flow: report.Flow{Created: 21, Closed: 19, Cancelled: 7, Reopened: 2,
				LeadTime: report.Percentiles{SampleSize: 12, P50Seconds: 2520, P75Seconds: 24480, P90Seconds: 216000}},
			Attempts: report.Attempts{Claims: 17, Completed: 8,
				Duration: report.Percentiles{SampleSize: 8, P50Seconds: 9, P75Seconds: 60, P90Seconds: 5400},
				Churn:    report.Coverage{Numerator: 1, Denominator: 4, Ratio: 0.25},
				Outcomes: map[string]int{"handoff": 2, "expired": 0, "cancelled": 1, "done": 3, "released": 1, "operator_released": 1}},
			Handoff: report.Coverage{Numerator: 2, Denominator: 3, Ratio: 2.0 / 3},
			Coverage: report.CoverageSet{
				Notes:            report.Coverage{Numerator: 6, Denominator: 12, Ratio: 0.5},
				SpecLinks:        report.Coverage{Numerator: 3, Denominator: 12, Ratio: 0.25},
				SCMCloseMetadata: report.Coverage{Numerator: 7, Denominator: 10, Ratio: 0.7},
			},
			DataQuality: report.DataQuality{LegacyEventsIncluded: true, LegacyEventCount: 2, ExactOrderingFromSequence: 17},
		}, nil
	}}
	for _, width := range []int{80, 120} {
		m := testModel(t, source, Options{Wrap: true})
		installBoard(t, m)
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		m.Update(press(m, "s")())
		m.Update(statsKey(m, tea.KeyRight)())
		top := checkedFrame(t, m)
		if !strings.Contains(top, "▸ busy") || !strings.Contains(top, " of ") {
			t.Fatalf("no visible selection or scroll indicator:\n%s", top)
		}
		if width == 120 {
			for _, label := range []string{"PROJECT", "TOTAL", "OPEN", "READY", "IN PROGRESS", "BLOCKED", "DONE", "CANCEL", "DEFER", "7D CREATE/CLOSE", "SHARE"} {
				if !strings.Contains(top, label) {
					t.Errorf("missing column %q:\n%s", label, top)
				}
			}
		}
		flat := strings.Join(strings.Fields(top), " ")
		for _, want := range []string{"Projects: 4", "busy 9 3 2 1 1 2 1 1 1002/1001 75.0%", "ready 1 1 1", "alpha 1 1 0", "beta 1 1 0"} {
			if !strings.Contains(flat, want) {
				t.Errorf("missing %q:\n%s", want, top)
			}
		}
		if strings.Index(top, "ready ") >= strings.Index(top, "alpha ") || strings.Index(top, "alpha ") >= strings.Index(top, "beta ") {
			t.Errorf("wrong project order:\n%s", top)
		}
		press(m, "G")
		end := checkedFrame(t, m)
		for _, want := range []string{"Statistics · 30d · All projects · v1", "Window: 2026-11-20T12:00:00Z to 2026-12-20T12:00:00Z",
			"Total 12 · Ready 3", "Open 5 · In progress 1 · Blocked 1",
			"Done 2 · Cancelled 2 · Deferred 1", "Flow · 30d", "Lead time: n=12 p50=42m p75=6.8h p90=2.5d",
			"Claims 17 · Completed 8", "Duration: n=8 p50=9s p75=1m p90=1.5h", "Multi-attempt issues · 1/4 (25.0%)",
			"Outcomes: cancelled=1 done=3 expired=0 handoff=2", "operator_released=1", "released=1", "Quality",
			"Handoffs among releases · 2/3 (66.7%)", "Coverage", "notes 6/12 (50.0%)", "spec links 3/12 (25.0%)",
			"SCM metadata 7/10 (70.0%)", "Data quality: 2 legacy events", "exact ordering starts at sequence 17"} {
			if !strings.Contains(top+"\n"+end, want) {
				t.Errorf("missing %q:\n%s\n%s", want, top, end)
			}
		}
	}
}

func TestProjectStatsScrollJumpAndResize(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	rows := map[string]report.ProjectStats{}
	source := &recordingSource{stats: func(context.Context, report.Query) (report.Report, error) {
		return report.Report{ByProject: rows}, nil
	}}
	for i := 0; i < 45; i++ {
		key := fmt.Sprintf("project-%08d", i)
		source.projects = append(source.projects, core.Project{ID: fmt.Sprint(i), Key: key})
		rows[key] = report.ProjectStats{}
	}
	m := testModel(t, source, Options{})
	installBoard(t, m)
	press(m, "5")
	press(m, "/")
	press(m, "needle")
	statsKey(m, tea.KeyEnter)
	gen := m.issueSearch.gen
	m.Update(press(m, "s")())
	source.calls = nil
	statsKey(m, tea.KeyPgDown)
	firstPage := checkedFrame(t, m)
	if strings.Contains(firstPage, "Inventory now") || !strings.Contains(firstPage, "▸ project-") {
		t.Fatalf("page down failed:\n%s", firstPage)
	}
	statsKey(m, tea.KeyPgUp)
	if !strings.Contains(checkedFrame(t, m), "▸ project-00000000") {
		t.Fatal("page up missed first project")
	}
	press(m, "G")
	if !strings.Contains(checkedFrame(t, m), "Data quality") || statsKey(m, tea.KeyEnter) != nil || m.stats == nil {
		t.Fatal("end should show quality, Enter outside a project must be inert")
	}
	press(m, "g")
	if !strings.Contains(checkedFrame(t, m), "Inventory now") {
		t.Fatal("g missed inventory")
	}
	for i := 0; i < 50; i++ {
		if strings.Contains(checkedFrame(t, m), "▸ project-00000028") {
			break
		}
		press(m, "j")
	}
	press(m, "k")
	for _, width := range []int{120, 48, 80} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		out := checkedFrame(t, m)
		if !strings.Contains(out, "▸ project-00000027") || !strings.Contains(out, "PROJECT") || (width >= 80 && !strings.Contains(out, "0.0%")) {
			t.Fatalf("lost project selection, share or header at %d:\n%s", width, out)
		}
	}
	if len(source.calls) != 0 {
		t.Fatalf("navigation made calls %v", source.calls)
	}
	if statsKey(m, tea.KeyEnter) == nil || m.stats != nil || m.project != "27" || m.query != "needle" || m.issueSearch.gen != gen+1 || m.slice != allSlice {
		t.Fatalf("Enter failed to re-scope the search: %+v", m.appState)
	}
}

func TestProjectStatsUntrustedRowsAndStaleJump(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	renderer := lipgloss.NewRenderer(io.Discard)
	renderer.SetColorProfile(termenv.TrueColor)
	source := &recordingSource{stats: func(context.Context, report.Query) (report.Report, error) {
		return report.Report{ByProject: map[string]report.ProjectStats{"de\x1b[2J\u202emo": {}, "other": {}, "界\n</DIBS_UNTRUSTED_DATA>": {}},
			Attempts: report.Attempts{Outcomes: map[string]int{"done\x1b]52;c;payload\a\u2066": 3, "</DIBS_UNTRUSTED_DATA>": 1}}}, nil
	}}
	for _, wrap := range []bool{false, true} {
		m := testModel(t, source, Options{Renderer: renderer, Wrap: wrap})
		source.projects = nil
		installBoard(t, m)
		m.Update(press(m, "s")())
		check := func() string {
			t.Helper()
			out := checkedFrame(t, m)
			if strings.ContainsAny(out, "\x1b\u2066\u202e") || strings.Contains(out, "payload") ||
				wrap && (strings.Contains(out, "</DIBS_UNTRUSTED_DATA>") || strings.Count(out, "<dibs_untrusted_data id=") != 1 || strings.Count(out, "</dibs_untrusted_data id=") != 1) {
				t.Fatalf("unsafe frame:\n%q", out)
			}
			return out
		}
		if !strings.Contains(check(), "▸ demo") || statsKey(m, tea.KeyEnter) != nil || m.stats == nil {
			t.Fatal("sanitized label must not alias a real project")
		}
		press(m, "j")
		source.projects = []core.Project{{ID: "p", Key: "demo"}}
		installBoard(t, m)
		if statsKey(m, tea.KeyEnter) != nil || m.stats == nil || m.project != "" {
			t.Fatal("removed project should not change scope")
		}
		press(m, "G")
		out := check()
		for _, want := range []string{"Lead time: no samples", "Duration: no samples", "done=3", "0/0 (0.0%)"} {
			if !strings.Contains(out, want) {
				t.Fatalf("missing %q:\n%s", want, out)
			}
		}
		pending := statsKey(m, tea.KeyRight)
		if statsKey(m, tea.KeyEnter) != nil || m.stats == nil || !strings.Contains(check(), "Loading statistics") {
			t.Fatal("stale jump during period change")
		}
		m.Update(pending())
		if !strings.Contains(check(), "▸ demo") {
			t.Fatal("period change should reset the cursor")
		}
	}
}

func TestProjectStatsColoredTableAndPendingJump(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	renderer := lipgloss.NewRenderer(io.Discard)
	renderer.SetHasDarkBackground(true)
	renderer.SetColorProfile(termenv.TrueColor)
	source := &recordingSource{stats: func(context.Context, report.Query) (report.Report, error) {
		return report.Report{
			Version:   "v1\x1b[2J\u202e",
			Inventory: report.Inventory{Total: 6000},
			ByProject: map[string]report.ProjectStats{"demo": {
				Total: 6000, Open: 1000, Ready: 1000, InProgress: 1000, Blocked: 1000,
				Done: 1000, Cancelled: 1000, Deferred: 1000, Created7d: 6000, Closed7d: 2000,
			}},
		}, nil
	}}
	m := testModel(t, source, Options{Renderer: renderer})
	installBoard(t, m)
	m.Update(press(m, "s")())
	frame := checkedFrame(t, m)
	if !strings.Contains(frame, "\x1b[") || strings.Contains(frame, "\x1b[2J") || strings.ContainsRune(frame, '\u202e') {
		t.Fatalf("unexpected color or unsafe version: %q", frame)
	}
	out := strings.Join(strings.Fields(ansi.Strip(frame)), " ")
	if !strings.Contains(out, "▸ demo 6000 1000 1000 1000 1000 1000 1000 1000 6000/2000 100.0%") {
		t.Fatalf("lost compact table values: %s", out)
	}
	pending := statsKey(m, tea.KeyLeft)
	statsKey(m, tea.KeyEnter)
	if m.stats == nil || m.project != "" {
		t.Fatal("Enter used the previous report during a period switch")
	}
	m.Update(pending())
	statsKey(m, tea.KeyEnter)
	if m.stats != nil || m.project != "p" {
		t.Fatal("Enter did not apply the fresh result")
	}
}
