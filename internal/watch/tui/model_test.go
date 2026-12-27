package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/report"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var testNow = time.Date(2026, 12, 20, 14, 30, 0, 0, time.UTC)

type recordingSource struct {
	discussions map[string]core.Discussion
	searchPage  func(context.Context, core.IssueSearchParams) (core.IssueSearchPage, error)
	evidence    []core.Evidence
	evidenceErr error
	links       []core.ArtifactRef
	artifacts   []core.Artifact
	linksErr    error
	missing     map[string]core.Issue
	calls       []string
	issues      []core.Issue
	ready       []core.Issue
	events      []core.Event
	notes       []core.Note
	watchErr    error
	watchPage   core.EventPage
	projectErr  error
	projects    []core.Project
	stats       func(context.Context, report.Query) (report.Report, error)
}

func (s *recordingSource) GetStats(ctx context.Context, query report.Query) (report.Report, error) {
	s.calls = append(s.calls, "stats:"+query.Project+":"+query.Since)
	if s.stats != nil {
		return s.stats(ctx, query)
	}
	return report.Report{}, nil
}

func (s *recordingSource) ListProjects(context.Context) ([]core.Project, error) {
	s.calls = append(s.calls, "projects")
	if s.projects != nil {
		return s.projects, s.projectErr
	}
	return []core.Project{{ID: "p2", Key: "other"}, {ID: "p", Key: "demo"}}, s.projectErr
}

func (s *recordingSource) ListIssuesWithFilters(_ context.Context, params core.IssueListParams) ([]core.Issue, error) {
	s.calls = append(s.calls, "issues")
	return s.issues, nil
}

func (s *recordingSource) SearchIssues(ctx context.Context, params core.IssueSearchParams) (core.IssueSearchPage, error) {
	s.calls = append(s.calls, "search:"+params.Query+":"+params.After)
	if s.searchPage != nil {
		return s.searchPage(ctx, params)
	}
	return core.IssueSearchPage{}, errors.New("unexpected issue search")
}

func (s *recordingSource) ListReadyIssues(_ context.Context, project, repo string, tags []string) ([]core.Issue, error) {
	s.calls = append(s.calls, "ready:"+project+":"+repo)
	return s.ready, nil
}

func (s *recordingSource) RecentEvents(context.Context, int) (core.EventPage, error) {
	s.calls = append(s.calls, "recent")
	return core.EventPage{Events: []core.Event{{Sequence: 1}}, NextSince: "anchor"}, nil
}

func (s *recordingSource) WatchEvents(_ context.Context, cursor string, _, wait int) (core.EventPage, error) {
	s.calls = append(s.calls, fmt.Sprintf("watch:%s:%d", cursor, wait))
	return s.watchPage, s.watchErr
}

func (s *recordingSource) GetIssue(_ context.Context, id string) (core.Issue, *core.IssueLease, error) {
	s.calls = append(s.calls, "get:"+id)
	for _, issue := range s.issues {
		if issue.ID == id {
			return issue, nil, nil
		}
	}
	if issue, ok := s.missing[id]; ok {
		return issue, nil, nil
	}
	return core.Issue{}, nil, errors.New("unknown issue")
}

func (s *recordingSource) ListEvents(_ context.Context, id string) ([]core.Event, error) {
	s.calls = append(s.calls, "events:"+id)
	return s.events, nil
}

func (s *recordingSource) ListNotes(_ context.Context, id string) ([]core.Note, error) {
	s.calls = append(s.calls, "notes:"+id)
	return s.notes, nil
}

func (s *recordingSource) GetDiscussion(_ context.Context, id, viewer string) (core.Discussion, error) {
	s.calls = append(s.calls, "discussion:"+id+":"+viewer)
	if d, ok := s.discussions[id+":"+viewer]; ok {
		return d, nil
	}
	return core.Discussion{}, errors.New("unexpected discussion read")
}

func (s *recordingSource) ReadDiscussionRound(context.Context, string, string, string) (core.DiscussionRound, error) {
	s.calls = append(s.calls, "read-discussion-round")
	return core.DiscussionRound{}, errors.New("unexpected round read")
}

func testModel(t *testing.T, source *recordingSource, opts Options) *Model {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	m := NewModel(ctx, source, opts)
	m.now = testNow
	return m
}

func installBoard(t *testing.T, m *Model) {
	t.Helper()
	snapshot := m.refresh(true)().(snapshotMsg)
	if snapshot.err != "" {
		t.Fatal(snapshot.err)
	}
	snapshot.at = testNow
	m.Update(snapshot)
}

func press(m *Model, key string) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	return cmd
}

func loadCurrentDetail(t *testing.T, m *Model) {
	t.Helper()
	cmd := m.loadDetail(detailDueMsg{m.currentDetailKey(), m.requestGen})
	if cmd == nil {
		t.Fatal("detail command unavailable")
	}
	m.Update(cmd())
}

func TestWatchInteractiveDelimitsFramesWithinTerminal(t *testing.T) {
	source := &recordingSource{issues: []core.Issue{{
		ID: "i", ShortID: "demo-1", ProjectID: "p", Status: "in_progress",
		Title: "title </DIBS_UNTRUSTED_DATA> \x1b[2J", Description: "fixture </DIBS_UNTRUSTED_DATA>",
	}}}
	renderer := lipgloss.NewRenderer(io.Discard)
	m := testModel(t, source, Options{Wrap: true, Renderer: renderer})
	installBoard(t, m)
	tag := regexp.MustCompile(`<dibs_untrusted_data id="([a-f0-9]{32})">`)
	firstID := ""
	for _, w := range []int{72, 80, 109, 110, 118} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 24})
		press(m, "enter")
		loadCurrentDetail(t, m)
		first := checkedFrame(t, m)
		match := tag.FindStringSubmatch(first)
		if len(match) != 2 || strings.Count(first, "</dibs_untrusted_data id="+fmt.Sprintf("%q", match[1])+">") != 1 ||
			match[1] == firstID || !strings.Contains(first, "&lt;/DIBS_UNTRUSTED_DATA>") || strings.Contains(first, "\x1b") {
			t.Fatalf("invalid framed view at %d: %q", w, first)
		}
		firstID = match[1]
	}
	m.Update(tea.WindowSizeMsg{Width: 58, Height: 24})
	if out := m.View(); out != "Enlarge terminal to show the board." {
		t.Fatalf("small terminal exposed stored text: %q", out)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 6})
	if out := m.View(); out != "Enlarge terminal to show the board." {
		t.Fatalf("short terminal exposed stored text: %q", out)
	}
}

func checkedFrame(t *testing.T, m *Model) string {
	t.Helper()
	out := m.View()
	lines := strings.Split(out, "\n")
	if len(lines) > m.height {
		t.Fatalf("frame would overflow height %d: %q", m.height, out)
	}
	for _, line := range lines {
		if ansi.StringWidth(line) > m.width {
			t.Fatalf("line would overflow width %d: %q", m.width, line)
		}
	}
	return out
}

func TestWatchInteractiveAppearanceAndNoColor(t *testing.T) {
	source := &recordingSource{issues: []core.Issue{
		{ID: "one", ShortID: "demo-1", ProjectID: "p", Status: "in_progress", Title: "first", IssueType: "task", Priority: 2},
	}}
	t.Setenv("CLICOLOR_FORCE", "1")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "1")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	renderer := lipgloss.NewRenderer(io.Discard)
	renderer.SetHasDarkBackground(true)
	m := testModel(t, source, Options{Renderer: renderer})
	installBoard(t, m)
	m.Update(tea.WindowSizeMsg{Width: 118, Height: 24})
	styled := checkedFrame(t, m)
	if !strings.Contains(styled, "\x1b") {
		t.Fatal("forced color renderer emitted no styles")
	}
	for _, text := range []string{"╭", "▸ demo-1", "[STALE]", "● LIVE", "P2", "[1:Active]"} {
		if !strings.Contains(ansi.Strip(styled), text) {
			t.Errorf("missing %q in %s", text, styled)
		}
	}
	t.Setenv("NO_COLOR", "1")
	m.styles = newBoardStyles(renderer, false)
	m.live.stale = "disconnected"
	m.live.retryAt = m.now.Add(time.Second)
	out := checkedFrame(t, m)
	if strings.Contains(out, "\x1b") || !strings.Contains(out, "▲ STALE") || !strings.Contains(out, "╭") {
		t.Fatalf("bad NO_COLOR frame: %q", out)
	}
}

func TestWatchSelectionFiltersResizeAndCopy(t *testing.T) {
	one := core.Issue{ID: "one", ShortID: "demo-1", ProjectID: "p", Status: "open", Tags: []string{"area/Cli"}}
	two := core.Issue{ID: "two", ShortID: "other-1", ProjectID: "p2", Status: "open", Title: "Watch issue"}
	source := &recordingSource{
		issues: []core.Issue{one, two}, ready: []core.Issue{two, one},
		searchPage: func(_ context.Context, params core.IssueSearchParams) (core.IssueSearchPage, error) {
			if params.Query != "CLI" {
				t.Fatalf("unexpected query %q", params.Query)
			}
			return core.IssueSearchPage{Matches: []core.IssueSearchMatch{
				{IssueID: "one", MatchedFields: []core.IssueMatchField{core.IssueMatchTag}},
			}}, nil
		},
	}
	var clipboard bytes.Buffer
	m := testModel(t, source, Options{CopyTo: &clipboard, Project: "p"})
	installBoard(t, m)
	press(m, "2")
	if !slices.Equal(m.visibleIDs(), []string{"one"}) {
		t.Fatalf("project filter: %v", m.visibleIDs())
	}
	press(m, "p")
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !slices.Equal(m.visibleIDs(), []string{"two", "one"}) {
		t.Fatalf("lost Ready order: %v", m.visibleIDs())
	}
	press(m, "g")
	press(m, "enter")
	press(m, "]")
	press(m, "1")
	if m.selectedIssueID != "two" || !strings.Contains(m.View(), "[off-filter]") {
		t.Fatal("filter discarded open detail")
	}
	m.Update(tea.WindowSizeMsg{Width: 118, Height: 24})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !m.detailFocus || m.tab != historyTab || m.selectedIssueID != "two" || m.slice != activeSlice {
		t.Fatalf("resize lost state: %+v", m.appState)
	}
	m.Update(press(m, "y")())
	if got := clipboard.String(); got != "\x1b]52;c;b3RoZXItMQ==\a" {
		t.Fatalf("unexpected OSC 52: %q", got)
	}
	if !strings.Contains(m.View(), "Copied other-1") {
		t.Fatal("copy confirmation missing")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	press(m, "5")
	press(m, "/")
	if cmd := press(m, "q"); cmd == nil || m.query != "q" {
		t.Fatal("search q did not schedule literal search")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("CLI"), Paste: true})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(m.searchIssuePage(m.issueSearch.gen, "")())
	if !slices.Equal(m.visibleIDs(), []string{"one"}) {
		t.Fatalf("case-insensitive tag search failed: %v (%q)", m.visibleIDs(), m.query)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	press(m, "k")
	if m.selectedIssueID != "one" {
		t.Fatal("cursor did not move to next visible issue")
	}
	press(m, "4")
	if len(m.visibleIDs()) != 0 || !strings.Contains(m.View(), "No matching issues.") {
		t.Fatal("empty discussion slice included regular issues")
	}
}

type emptyHistorySource struct{ *recordingSource }

func (s emptyHistorySource) RecentEvents(context.Context, int) (core.EventPage, error) {
	// An empty daemon still returns a cursor, but sequence zero cannot
	// identify an event for the next long poll.
	return core.EventPage{Events: []core.Event{}, NextSince: "zero"}, nil
}

func TestWatchFirstUseEmptyHistory(t *testing.T) {
	source := emptyHistorySource{&recordingSource{}}
	m := NewModel(t.Context(), source, Options{})
	installBoard(t, m)
	if m.live.cursor != "" || !m.live.polling {
		t.Fatalf("first poll must start without a cursor, got %q, polling=%v", m.live.cursor, m.live.polling)
	}
	m.Update(watchPageMsg{at: testNow, page: core.EventPage{NextSince: "first", Events: []core.Event{{Sequence: 1, IssueID: "i"}}}})
	if m.live.cursor != "first" || !m.live.dirty["i"] {
		t.Fatal("first event was missed")
	}
}

func TestWatchLiveRefreshAndRecovery(t *testing.T) {
	lease := core.Issue{ID: "i", ShortID: "demo-1", Status: "in_progress", Holder: "codex",
		LeaseExpiresAt: testNow.Add(3 * time.Second).Format(time.RFC3339)}
	source := &recordingSource{issues: []core.Issue{lease}}
	m := testModel(t, source, Options{})
	installBoard(t, m)
	if !slices.Equal(source.calls, []string{"recent", "projects", "issues", "ready::"}) ||
		!m.live.polling || m.poll() != nil || m.live.cursor != "anchor" {
		t.Fatalf("startup calls %v, live state %+v", source.calls, m.live)
	}
	m.Update(clockMsg(testNow.Add(time.Second)))
	if m.live.refreshing {
		t.Fatal("TTL tick performed a snapshot read")
	}
	m.Update(watchPageMsg{at: testNow, page: core.EventPage{NextSince: "next", Events: []core.Event{{IssueID: "i"}}}})
	if m.live.refreshing || m.live.cursor != "next" || !m.live.dirty["i"] {
		t.Fatal("event was not coalesced")
	}
	_, refresh := m.Update(dirtyDueMsg{gen: m.live.dirtyGen})
	if refresh == nil || !m.live.refreshing {
		t.Fatal("debounced changes didn't start refresh")
	}
	snapshot := refresh().(snapshotMsg)
	snapshot.at = testNow.Add(2 * time.Second)
	// Events during a bulk refresh remain pending for a subsequent read.
	m.Update(watchPageMsg{at: snapshot.at, page: core.EventPage{NextSince: "next2", Events: []core.Event{{IssueID: "other"}}}})
	m.Update(snapshot)
	if !m.live.dirty["other"] || m.live.cursor != "next2" {
		t.Fatal("refresh lost in-flight changes")
	}
	lease.LeaseExpiresAt, lease.Holder = "", ""
	source.issues = []core.Issue{lease}
	_, refresh = m.Update(expiryMsg{at: testNow.Add(3 * time.Second), gen: m.live.snapshotGen})
	expired := refresh().(snapshotMsg)
	expired.at = m.now
	m.Update(expired)
	if !slices.Equal(m.visibleIDs(), []string{"i"}) || !strings.Contains(m.View(), "[STALE ") {
		t.Fatal("expired lease disappeared instead of becoming stale")
	}

	m.live.polling = false
	source.watchErr = &client.ClientError{Code: core.ErrValidationFailed, Message: "expired cursor"}
	m.Update(m.poll()())
	if !m.live.reanchor || m.live.retryDelay != 2*time.Second || !strings.Contains(m.View(), "▲ STALE") {
		t.Fatal("cursor rejection did not trigger visible backoff")
	}
	source.projectErr = errors.New("daemon disconnected")
	_, errorRefresh := m.Update(retryMsg{at: m.live.retryAt})
	failed := errorRefresh().(snapshotMsg)
	failed.at = m.now
	m.Update(failed)
	if m.live.retryDelay != 4*time.Second || len(m.visibleIDs()) != 1 {
		t.Fatal("retry backoff did not preserve the last good board")
	}
	source.projectErr = nil
	_, recovered := m.Update(retryMsg{at: m.live.retryAt})
	success := recovered().(snapshotMsg)
	success.at = m.now
	m.Update(success)
	if m.live.stale != "" || m.live.retryDelay != 0 || m.live.cursor != "anchor" ||
		!strings.Contains(m.View(), "● LIVE") {
		t.Fatal("successful resync didn't restore LIVE state")
	}
	if !slices.Contains(source.calls, "watch:next2:4000") {
		t.Fatalf("wrong poll cursor or wait: %v", source.calls)
	}
}

func TestWatchStaleDetailReplyAndBoundedCache(t *testing.T) {
	source := &recordingSource{issues: []core.Issue{{ID: "i", ShortID: "demo-1", Status: "in_progress"}}}
	m := testModel(t, source, Options{})
	installBoard(t, m)
	press(m, "enter")
	first := m.loadDetail(detailDueMsg{m.currentDetailKey(), m.requestGen})
	press(m, "]")
	m.Update(first())
	if m.data.details.Len() != 0 {
		t.Fatal("stale reply entered the cache")
	}
	loadCurrentDetail(t, m)
	if m.data.detail(m.currentDetailKey()) == nil {
		t.Fatal("current History reply missing")
	}
	for i := range maxDetails {
		m.data.putDetail(detailData{key: detailKey{issueID: fmt.Sprint(i), viewer: "owner"}})
	}
	if m.data.details.Len() != maxDetails || m.data.detail(m.currentDetailKey()) != nil {
		t.Fatal("LRU cache did not evict the oldest entry")
	}
}

func (s *recordingSource) ListEvidence(_ context.Context, id string) ([]core.Evidence, error) {
	s.calls = append(s.calls, "evidence:"+id)
	return s.evidence, s.evidenceErr
}

func (s *recordingSource) ListIssueLinks(_ context.Context, id string) ([]core.ArtifactRef, error) {
	s.calls = append(s.calls, "links:"+id)
	return s.links, s.linksErr
}

func (s *recordingSource) ListArtifacts(_ context.Context, repo string) ([]core.Artifact, error) {
	s.calls = append(s.calls, "artifacts:"+repo)
	return s.artifacts, nil
}
