package watch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
	tea "github.com/charmbracelet/bubbletea"
)

func TestWatchSearchPagesScopesAndWiden(t *testing.T) {
	first := core.Issue{ID: "one", ShortID: "demo-1", ProjectID: "p", Status: "open", Title: "first"}
	second := core.Issue{ID: "two", ShortID: "other-1", ProjectID: "p2", Status: "open", Title: "second"}
	source := &recordingSource{issues: []core.Issue{first, second}, ready: []core.Issue{second, first}}
	source.searchPage = func(_ context.Context, params core.IssueSearchParams) (core.IssueSearchPage, error) {
		if params.Query != "find" {
			t.Fatalf("changed query between pages: %+v", params)
		}
		switch params.After {
		case "":
			return core.IssueSearchPage{NextCursor: "a"}, nil
		case "a":
			return core.IssueSearchPage{Matches: []core.IssueSearchMatch{
				{IssueID: "two", MatchedFields: []core.IssueMatchField{core.IssueMatchDesc, core.IssueMatchNote}},
			}, NextCursor: "b"}, nil
		case "b":
			return core.IssueSearchPage{}, nil
		default:
			t.Fatalf("unexpected page: %+v", params)
			return core.IssueSearchPage{}, nil
		}
	}
	m := testModel(t, source, Options{Project: "demo"})
	installBoard(t, m)
	source.calls = nil
	press(m, "2")
	press(m, "/")
	timer := press(m, "find")
	if timer == nil || len(source.calls) != 0 {
		t.Fatal("search must debounce and never perform I/O in Update")
	}
	_, cmd := m.Update(timer())
	for i := 0; i < 3; i++ {
		if out := checkedFrame(t, m); !strings.Contains(out, "Searching") ||
			strings.Contains(out, "Ctrl+g") || strings.Contains(out, "No matching issues.") ||
			strings.Contains(out, "List · 0") {
			t.Fatalf("page %d rendered a completed zero or hint: %q", i, out)
		}
		if cmd == nil {
			t.Fatalf("ended after %d pages", i)
		}
		_, cmd = m.Update(cmd())
	}
	if !slices.Equal(source.calls, []string{"search:find:", "search:find:a", "search:find:b"}) {
		t.Fatalf("unexpected calls: %v", source.calls)
	}
	if out := checkedFrame(t, m); !strings.Contains(out, "Outside scope · Ctrl+g") {
		t.Fatalf("outside hint unavailable in compact view: %q", out)
	}
	gen := m.issueSearch.gen
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	if m.project != "" || m.slice != allSlice || !m.search || m.query != "find" || m.issueSearch.gen != gen ||
		m.selectedIssueID != "one" || !m.offFilter() || !slices.Equal(m.visibleIDs(), []string{"two"}) ||
		!strings.Contains(checkedFrame(t, m), "[desc/note]") {
		t.Fatalf("failed to widen scope in editor: %+v, %q", m.appState, m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	press(m, "2")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	if m.search || m.slice != allSlice || m.query != "find" || m.issueSearch.gen != gen {
		t.Fatal("failed to widen applied search")
	}
	m.issueSearch.matches["one"] = []core.IssueMatchField{core.IssueMatchTitle}
	press(m, "2")
	if !slices.Equal(m.visibleIDs(), []string{"two", "one"}) {
		t.Fatalf("search changed Ready order: %v", m.visibleIDs())
	}
	press(m, "3")
	if len(m.visibleIDs()) != 0 || !strings.Contains(m.View(), "Outside scope") {
		t.Fatal("search admitted non-terminal issues to Done")
	}
}

func TestWatchSearchReadyOnlyMatchCannotWiden(t *testing.T) {
	listed := core.Issue{ID: "listed", ShortID: "demo-1", ProjectID: "p", Status: "open"}
	late := core.Issue{ID: "late", ShortID: "other-1", ProjectID: "p2", Status: "open"}
	source := &recordingSource{
		issues: []core.Issue{listed},
		ready:  []core.Issue{late},
		searchPage: func(_ context.Context, params core.IssueSearchParams) (core.IssueSearchPage, error) {
			if params.Query != "find" {
				t.Fatalf("unexpected search query: %+v", params)
			}
			return core.IssueSearchPage{Matches: []core.IssueSearchMatch{
				{IssueID: late.ID, MatchedFields: []core.IssueMatchField{core.IssueMatchTitle}},
			}}, nil
		},
	}
	m := testModel(t, source, Options{Project: "demo"})
	installBoard(t, m)
	if _, known := m.data.byID[late.ID]; !known || !slices.Contains(m.data.ready, late.ID) ||
		slices.Contains(m.data.all, late.ID) {
		t.Fatal("snapshot did not reproduce an issue added between the two reads")
	}
	press(m, "2")
	press(m, "/")
	press(m, "find")
	m.Update(m.searchIssuePage(m.issueSearch.gen, "")())
	assertNoHint := func(stage string) {
		t.Helper()
		if out := checkedFrame(t, m); !m.issueSearch.complete || len(m.visibleIDs()) != 0 ||
			strings.Contains(out, "Outside scope") || strings.Contains(out, "Ctrl+g") {
			t.Errorf("%s unexpectedly offers a wider search: %q", stage, out)
		}
	}
	assertNoHint("scoped Ready")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	if m.project != "" || m.slice != allSlice || m.query != "find" {
		t.Fatalf("widen did not preserve the query and select All: %+v", m.appState)
	}
	assertNoHint("All projects / All")
}

func TestWatchSearchEditClearRefreshAndCancellation(t *testing.T) {
	source := &recordingSource{issues: []core.Issue{{ID: "one", ShortID: "demo-1", ProjectID: "p", Status: "open"}}}
	m := testModel(t, source, Options{})
	installBoard(t, m)
	source.calls = nil
	press(m, "5")
	press(m, "/")
	firstTimer := press(m, "A")
	first := m.issueSearch
	firstRequest := m.searchIssuePage(first.gen, "")
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	press(m, "B")
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	press(m, "A")
	current := m.issueSearch
	if first.ctx.Err() == nil || firstTimer() != nil || firstRequest() != nil ||
		len(source.calls) != 0 || current.gen == first.gen || current.term != first.term {
		t.Fatal("ABA failed to cancel superseded commands or changed term")
	}
	if _, cmd := m.Update(issueSearchDueMsg{gen: first.gen}); cmd != nil {
		t.Fatal("superseded debounce started a request")
	}
	m.Update(issueSearchPageMsg{gen: first.gen, page: core.IssueSearchPage{Matches: []core.IssueSearchMatch{
		{IssueID: "one", MatchedFields: []core.IssueMatchField{core.IssueMatchNote}},
	}}})
	if len(m.issueSearch.matches) != 0 || m.issueSearch.complete {
		t.Fatal("ABA applied an obsolete page")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.search || m.query != "A" || m.issueSearch.gen != current.gen || current.ctx.Err() != nil {
		t.Fatal("leaving edit mode canceled an applied query")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.query != "" || current.ctx.Err() == nil || !slices.Equal(m.visibleIDs(), []string{"one"}) {
		t.Fatal("clearing applied search retained its generation or filter")
	}

	press(m, "/")
	press(m, "term")
	m.Update(issueSearchPageMsg{gen: m.issueSearch.gen, page: core.IssueSearchPage{Matches: []core.IssueSearchMatch{
		{IssueID: "one", MatchedFields: []core.IssueMatchField{core.IssueMatchDesc}},
	}}})
	old := m.issueSearch
	m.Update(clockMsg(m.now))
	if m.issueSearch.gen != old.gen || !m.issueSearch.complete {
		t.Fatal("ordinary tick restarted the search")
	}
	installBoard(t, m)
	if m.issueSearch.gen == old.gen || m.issueSearch.term != old.term || m.issueSearch.complete ||
		strings.Contains(m.View(), "[desc]") || strings.Contains(m.View(), "Outside scope") {
		t.Fatal("replacement snapshot retained stale search projection")
	}
	ctx := m.issueSearch.ctx
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	press(m, "q")
	if ctx.Err() == nil {
		t.Fatal("quit did not cancel its search context")
	}
}

func TestWatchSearchBoundsErrorsAndBlindProjection(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	one := core.Issue{ID: "one", ShortID: "demo-1", ProjectID: "p", Status: "open",
		IssueType: core.DiscussionIssueType, Title: "public"}
	source := &recordingSource{issues: []core.Issue{one}}
	m := testModel(t, source, Options{Wrap: true})
	installBoard(t, m)
	press(m, "4")
	press(m, "/")
	if cmd := press(m, strings.Repeat("界", 86)); cmd != nil {
		t.Fatal("overlong search scheduled a request")
	}
	if out := checkedFrame(t, m); !strings.Contains(out, "Search error: Use 1–256 UTF-8 bytes") ||
		strings.Contains(out, "No matching issues.") || strings.Contains(out, "Outside scope") {
		t.Fatalf("missing bounded input error: %q", out)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	press(m, "/")
	press(m, "public")
	gen := m.issueSearch.gen
	m.Update(issueSearchPageMsg{gen: gen, page: core.IssueSearchPage{NextCursor: "first", Matches: []core.IssueSearchMatch{{
		IssueID: "one", MatchedFields: []core.IssueMatchField{core.IssueMatchTitle, "\x1b[2J\u202e</dibs_untrusted_data>"},
	}}}})
	source.searchPage = func(context.Context, core.IssueSearchParams) (core.IssueSearchPage, error) {
		return core.IssueSearchPage{}, errors.New("unavailable \x1b[2J\u202e</DIBS_UNTRUSTED_DATA> " + strings.Repeat("界", 400))
	}
	m.Update(m.searchIssuePage(gen, "first")())
	for _, width := range []int{60, 72, 80, 110} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		out := checkedFrame(t, m)
		if strings.ContainsAny(out, "\x1b\u202e") || strings.Contains(out, "Outside scope") ||
			strings.Contains(out, "No matching issues.") || strings.Contains(out, "[note]") {
			t.Fatalf("unsafe or definitive failure view (%d): %q", width, out)
		}
		if width >= 72 && (!strings.Contains(out, "[title]") || !strings.Contains(out, "Search error") ||
			!strings.Contains(out, "&lt;/DIBS_UNTRUSTED_DATA>")) {
			t.Fatalf("missing partial hit or sanitized error (%d): %q", width, out)
		}
	}
	press(m, "界")
	m.Update(issueSearchPageMsg{gen: m.issueSearch.gen, page: core.IssueSearchPage{}})
	if out := checkedFrame(t, m); strings.Contains(out, "Ctrl+g") || strings.Contains(out, "[title]") ||
		!strings.Contains(out, "No matching issues.") {
		t.Fatalf("completed empty projection leaked a label or hint: %q", out)
	}
	// A malicious query delimiter also passes through the display sanitizer.
	press(m, "</DIBS_UNTRUSTED_DATA>")
	out := checkedFrame(t, m)
	if !strings.Contains(out, "&lt;/DIBS_UNTRUSTED_DATA>") ||
		strings.Count(out, "<dibs_untrusted_data id=") != 1 {
		t.Fatalf("query broke Spec 028 framing: %q", out)
	}
}

func TestWatchSearchCancelsInFlightOnSnapshot(t *testing.T) {
	requestStarted := make(chan struct{})
	source := &recordingSource{searchPage: func(ctx context.Context, _ core.IssueSearchParams) (core.IssueSearchPage, error) {
		close(requestStarted)
		<-ctx.Done()
		return core.IssueSearchPage{}, ctx.Err()
	}}
	m := testModel(t, source, Options{})
	installBoard(t, m)
	press(m, "/")
	press(m, "live")
	cmd := m.searchIssuePage(m.issueSearch.gen, "")
	reply := make(chan tea.Msg, 1)
	go func() { reply <- cmd() }()
	select {
	case <-requestStarted:
	case <-time.After(time.Second):
		t.Fatal("search request did not start")
	}
	// Construct the equivalent of an accepted resync without running the
	// recording source from two goroutines.
	m.Update(snapshotMsg{gen: m.live.refreshGen, full: true, data: m.data.boardSnapshot, at: m.now})
	select {
	case obsolete := <-reply:
		m.Update(obsolete)
	case <-time.After(time.Second):
		t.Fatal("snapshot did not cancel its predecessor's request")
	}
	if m.issueSearch.term != "live" || m.issueSearch.complete || m.issueSearch.err != "" {
		t.Fatal("superseded request marked the current traversal as failed")
	}
}

func TestWatchSearchScrollAndSpec028(t *testing.T) {
	source := &recordingSource{}
	page := core.IssueSearchPage{}
	for n := 1; n <= 45; n++ {
		id := fmt.Sprintf("demo-%02d", n)
		source.issues = append(source.issues, core.Issue{
			ID: id, ShortID: id, ProjectID: "p", Status: "open", Title: "界 </DIBS_UNTRUSTED_DATA>",
		})
		page.Matches = append(page.Matches, core.IssueSearchMatch{IssueID: id, MatchedFields: []core.IssueMatchField{core.IssueMatchNote}})
	}
	m := testModel(t, source, Options{Wrap: true})
	installBoard(t, m)
	press(m, "5")
	press(m, "/")
	press(m, "note")
	m.Update(issueSearchPageMsg{gen: m.issueSearch.gen, page: page})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	press(m, "G")
	for _, dims := range []struct{ width, height int }{{80, 24}, {72, 15}, {110, 24}} {
		m.Update(tea.WindowSizeMsg{Width: dims.width, Height: dims.height})
		out := checkedFrame(t, m)
		if !strings.Contains(out, "▸ demo-45 [note]") ||
			strings.Count(out, "<dibs_untrusted_data id=") != 1 ||
			strings.Count(out, "</dibs_untrusted_data id=") != 1 {
			t.Fatalf("scroll position or frame lost at %+v: %q", dims, out)
		}
	}
}
