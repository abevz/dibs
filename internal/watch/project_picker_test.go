package watch

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func TestProjectPickerStartupScope(t *testing.T) {
	for _, scope := range []string{"demo", "p", "", "unknown"} {
		t.Run(fmt.Sprintf("%q", scope), func(t *testing.T) {
			m := testModel(t, &recordingSource{}, Options{Project: scope})
			installBoard(t, m)
			press(m, "p")
			out := checkedFrame(t, m)
			all, demo, other := strings.Index(out, "All projects"), strings.Index(out, "demo"), strings.Index(out, "other")
			if !(0 <= all && all < demo && demo < other) {
				t.Fatalf("unexpected project order: %q", out)
			}
			want := "▸ All projects"
			if scope == "p" || scope == "demo" {
				want = "▸ demo"
			}
			if !strings.Contains(out, want) || m.project != scope {
				t.Fatalf("opening changed scope or missed %q: %q (%q)", want, out, m.project)
			}
		})
	}
}

func TestProjectPickerInputAndOffFilter(t *testing.T) {
	source := &recordingSource{
		projects: []core.Project{
			{ID: "p", Key: "demo", Name: "Demo"},
			{ID: "p2", Key: "other", Name: "Équipe infrastructure"},
		},
		issues: []core.Issue{
			{ID: "i1", ShortID: "demo-1", ProjectID: "p", Status: "open", Title: "match demo"},
			{ID: "i2", ShortID: "other-1", ProjectID: "p2", Status: "open", Title: "match other"},
		},
		searchPage: func(_ context.Context, params core.IssueSearchParams) (core.IssueSearchPage, error) {
			if params.Query != "match" || params.After != "" {
				t.Fatalf("unexpected search request: %+v", params)
			}
			return core.IssueSearchPage{Matches: []core.IssueSearchMatch{
				{IssueID: "i1", MatchedFields: []core.IssueMatchField{core.IssueMatchTitle}},
				{IssueID: "i2", MatchedFields: []core.IssueMatchField{core.IssueMatchTitle}},
			}}, nil
		},
	}
	m := testModel(t, source, Options{Project: "demo"})
	installBoard(t, m)
	press(m, "5")
	press(m, "/")
	runPickerCommands(m, press(m, "match"))
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	press(m, "enter")
	loadCurrentDetail(t, m)
	source.calls = nil
	checkKey := func(msg tea.KeyMsg) {
		t.Helper()
		if _, cmd := m.Update(msg); cmd != nil {
			t.Fatalf("key %q returned a command", msg)
		}
	}
	assertDashboard := func(scope string, calls ...string) {
		t.Helper()
		if m.project != scope || m.query != "match" || m.search || m.slice != allSlice ||
			m.selectedIssueID != "i1" || !m.detailFocus || !slices.Equal(source.calls, calls) {
			t.Fatalf("dashboard changed: %+v; calls: %v", m.appState, source.calls)
		}
	}
	press(m, "p")
	for _, input := range []string{"q", "r", "p", "/", "5", "y", "?"} {
		checkKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(input)})
	}
	checkKey(tea.KeyMsg{Type: tea.KeyTab})
	checkKey(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(checkedFrame(t, m), "No matching projects.") {
		t.Fatal("Enter should leave the empty picker open")
	}
	_, quit := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if quit == nil {
		t.Fatal("Ctrl+C did not quit")
	}
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatal("Ctrl+C returned an unexpected message")
	}
	gen := m.issueSearch.gen
	checkKey(tea.KeyMsg{Type: tea.KeyEsc})
	assertDashboard("demo")
	for _, prior := range []string{"demo", "p"} {
		assertDashboard(prior)
		press(m, "p")
		checkKey(tea.KeyMsg{Type: tea.KeyEnter})
		assertDashboard("p")
		if m.issueSearch.gen != gen {
			t.Fatal("Esc or confirming the same project changed search generation")
		}
	}

	applyScope := func(scope string) {
		t.Helper()
		gen := m.issueSearch.gen
		source.calls = nil
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		assertDashboard(scope)
		if cmd == nil || m.issueSearch.gen != gen+1 || m.issueSearch.complete {
			t.Fatal("scope change did not schedule exactly one revalidation")
		}
		runPickerCommands(m, cmd)
		assertDashboard(scope, "search:match:")
		if !m.issueSearch.complete {
			t.Fatal("scope revalidation did not finish")
		}
	}

	press(m, "p")
	checkKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("ÉQUIPE界"), Paste: true})
	checkKey(tea.KeyMsg{Type: tea.KeyBackspace})
	if out := checkedFrame(t, m); !strings.Contains(out, "▸ other") || strings.Contains(out, "All projects") {
		t.Fatalf("Unicode name or Backspace did not filter: %q", out)
	}
	applyScope("p2")
	if !slices.Equal(m.visibleIDs(), []string{"i2"}) || !strings.Contains(m.View(), "[off-filter]") {
		t.Fatalf("applying project lost off-filter detail: %q", m.View())
	}

	press(m, "p")
	press(m, "OTH")
	if out := checkedFrame(t, m); !strings.Contains(out, "▸ other") || strings.Contains(out, "All projects") {
		t.Fatalf("project key did not match case-insensitively: %q", out)
	}
	checkKey(tea.KeyMsg{Type: tea.KeyEsc})
	press(m, "p")
	press(m, "ALL")
	checkKey(tea.KeyMsg{Type: tea.KeySpace})
	press(m, "pro")
	applyScope("")
	if !slices.Equal(m.visibleIDs(), []string{"i1", "i2"}) || strings.Contains(m.View(), "[off-filter]") {
		t.Fatal("widened picker scope did not restore both matches and clear off-filter")
	}
}

// Execute the same command/message chain as the Bubble Tea event loop.
func runPickerCommands(m *Model, cmd tea.Cmd) {
	for cmd != nil {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, child := range batch {
				runPickerCommands(m, child)
			}
			return
		}
		_, cmd = m.Update(msg)
	}
}

func TestProjectPickerRevalidationFencesOldSearch(t *testing.T) {
	source := &recordingSource{searchPage: func(context.Context, core.IssueSearchParams) (core.IssueSearchPage, error) {
		return core.IssueSearchPage{Matches: []core.IssueSearchMatch{
			{IssueID: "i1", MatchedFields: []core.IssueMatchField{core.IssueMatchTitle}},
		}}, nil
	}}
	m := testModel(t, source, Options{Project: "demo"})
	installBoard(t, m)
	source.calls = nil
	press(m, "p")
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil || m.project != "p2" ||
		m.issueSearch.gen != 0 || len(source.calls) != 0 {
		t.Fatal("changing project with no query scheduled search work")
	}

	press(m, "/")
	timer := press(m, "match")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	old := m.issueSearch
	due := timer()
	_, request := m.Update(due)
	reply := request()
	press(m, "p")
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	_, next := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if next == nil || m.project != "p" || m.issueSearch.gen != old.gen+1 || old.ctx.Err() == nil {
		t.Fatal("changing scope did not supersede the pending search")
	}
	for _, stale := range []tea.Msg{due, reply} {
		if _, cmd := m.Update(stale); cmd != nil || m.issueSearch.complete || len(m.issueSearch.matches) != 0 {
			t.Fatal("superseded search work changed the current search")
		}
	}
	runPickerCommands(m, next)
	if !m.issueSearch.complete || !slices.Equal(source.calls, []string{"search:match:", "search:match:"}) {
		t.Fatalf("expected one old and one replacement query, got %v", source.calls)
	}
}

func TestProjectPickerScrollResizeAndSnapshot(t *testing.T) {
	source := &recordingSource{}
	for i := 44; i > 0; i-- {
		key := fmt.Sprintf("project-%02d", i)
		source.projects = append(source.projects, core.Project{ID: key + "-id", Key: key, Name: "共同作業"})
	}
	m := testModel(t, source, Options{Project: "project-42"})
	installBoard(t, m)
	press(m, "p")
	assertCursor := func(key string) {
		t.Helper()
		if out := checkedFrame(t, m); !strings.Contains(out, "▸ "+key) {
			t.Fatalf("cursor lost %q: %q", key, out)
		}
	}
	assertCursor("project-42")
	press(m, "PROJECT")
	for i := 0; i < 50; i++ {
		m.Update(tea.KeyMsg{Type: tea.KeyCtrlN})
	}
	assertCursor("project-44")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	assertCursor("project-43")
	m.Update(tea.WindowSizeMsg{Width: 31, Height: 6})
	assertCursor("project-43")
	m.Update(tea.WindowSizeMsg{Width: 16, Height: 2})
	assertCursor("project-43")

	// Insert ahead of the visible selection and reorder the snapshot source.
	source.projects = append(source.projects, core.Project{ID: "new", Key: "project-00"})
	slices.Reverse(source.projects)
	installBoard(t, m)
	assertCursor("project-43")
	if m.project != "project-42" || m.picker.query != "PROJECT" {
		t.Fatal("snapshot changed scope or picker query")
	}
	source.projects = slices.DeleteFunc(source.projects, func(project core.Project) bool {
		return project.Key == "project-43"
	})
	installBoard(t, m)
	assertCursor("project-44")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.picker != nil || m.project != "project-44-id" {
		t.Fatalf("wrong scope after snapshot: %q", m.project)
	}
}

func TestProjectPickerSanitizesAndFits(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	renderer := lipgloss.NewRenderer(io.Discard)
	renderer.SetColorProfile(termenv.TrueColor)
	source := &recordingSource{projects: []core.Project{
		{ID: "z", Key: "s\x1b[2Jame", Name: "Zulu"},
		{ID: "a", Key: "sa\u202eme", Name: "安全\x1b]2;hidden\x07\u2066 name </DIBS_UNTRUSTED_DATA>"},
	}}
	m := testModel(t, source, Options{Renderer: renderer})
	installBoard(t, m)
	press(m, "p")
	out := checkedFrame(t, m)
	first, second := strings.Index(out, "same  安全 name"), strings.Index(out, "same  Zulu")
	if first < 0 || first >= second || strings.ContainsAny(out, "\x1b\u202e\u2066") || strings.Contains(out, "hidden") {
		t.Fatalf("unsanitized output or nondeterministic tie-break: %q", out)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("安\x1b[2J\u202e全"), Paste: true})
	if out := checkedFrame(t, m); !strings.Contains(out, "▸ same") || strings.Contains(out, "Zulu") ||
		strings.ContainsAny(out, "\x1b\u202e\u2066") || m.picker.query != "安全" {
		t.Fatalf("sanitized matching failed: %q", out)
	}
	press(m, strings.Repeat("安全", 30))
	for _, width := range []int{1, 2, 11, 12, 31, 35, 40, 80} {
		for _, height := range []int{1, 2, 4, 5, 6, 24} {
			m.Update(tea.WindowSizeMsg{Width: width, Height: height})
			checkedFrame(t, m)
		}
	}

	m = testModel(t, source, Options{Wrap: true, Renderer: renderer})
	installBoard(t, m)
	press(m, "p")
	out = checkedFrame(t, m)
	if !strings.Contains(out, "&lt;/DIBS_UNTRUSTED_DATA>") ||
		strings.Count(out, `<dibs_untrusted_data id="`) != 1 ||
		strings.Count(out, `</dibs_untrusted_data id="`) != 1 {
		t.Fatalf("invalid framed picker: %q", out)
	}
	m.Update(tea.WindowSizeMsg{Width: 20, Height: 5})
	if out := checkedFrame(t, m); strings.Contains(out, "same") {
		t.Fatalf("small terminal exposed project text without framing: %q", out)
	}
}
