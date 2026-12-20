package watch

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/abevz/dibs/internal/core"
	tea "github.com/charmbracelet/bubbletea"
)

const issueSearchDebounce = 150 * time.Millisecond

type issueSearchState struct {
	gen      uint64
	term     string
	ctx      context.Context
	cancel   context.CancelFunc
	matches  map[string][]core.IssueMatchField
	complete bool
	err      string
}

type issueSearchDueMsg struct{ gen uint64 }

type issueSearchPageMsg struct {
	gen   uint64
	after string
	page  core.IssueSearchPage
	err   string
}

func (m *Model) startIssueSearch(revalidate bool) tea.Cmd {
	state := &m.issueSearch
	term := strings.TrimSpace(m.query)
	if term == state.term && (!revalidate || term == "") {
		return nil
	}
	m.cancelIssueSearch()
	*state = issueSearchState{gen: state.gen + 1, term: term}
	if term == "" {
		return nil
	}
	if _, err := core.NormalizeIssueSearchQuery(m.query); err != nil {
		state.err = "Use 1–256 UTF-8 bytes"
		return nil
	}
	state.ctx, state.cancel = context.WithCancel(m.ctx)
	state.matches = make(map[string][]core.IssueMatchField)
	gen := state.gen
	return liveTimer(state.ctx, issueSearchDebounce, func(time.Time) tea.Msg { return issueSearchDueMsg{gen} })
}

func (m *Model) cancelIssueSearch() {
	if m.issueSearch.cancel != nil {
		m.issueSearch.cancel()
		m.issueSearch.cancel = nil
	}
}

func (m *Model) searchIssuePage(gen uint64, after string) tea.Cmd {
	state := &m.issueSearch
	if gen != state.gen || state.cancel == nil {
		return nil
	}
	ctx, source, term := state.ctx, m.source, state.term
	return func() tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		page, err := source.SearchIssues(ctx, core.IssueSearchParams{Query: term, After: after})
		msg := issueSearchPageMsg{gen: gen, after: after, page: page}
		if err != nil {
			msg.err = singleLine(err.Error())
			if strings.TrimSpace(msg.err) == "" {
				msg.err = "Request failed"
			}
		}
		return msg
	}
}

func (m *Model) acceptIssueSearchPage(msg issueSearchPageMsg) tea.Cmd {
	state := &m.issueSearch
	if msg.gen != state.gen || state.cancel == nil {
		return nil
	}
	if msg.err == "" && msg.page.NextCursor != "" && msg.page.NextCursor <= msg.after {
		msg.err = "Search cursor did not advance"
	}
	if msg.err != "" {
		state.err = msg.err
		m.cancelIssueSearch()
		return nil
	}
	for _, hit := range msg.page.Matches {
		state.matches[hit.IssueID] = hit.MatchedFields
	}
	if msg.page.NextCursor != "" {
		return tea.Batch(m.afterFilter(), m.searchIssuePage(msg.gen, msg.page.NextCursor))
	}
	state.complete = true
	m.cancelIssueSearch()
	return m.afterFilter()
}

func (m *Model) widenIssueSearch() tea.Cmd {
	if m.issueSearch.term == "" {
		return nil
	}
	m.project, m.slice = "", allSlice
	return m.afterFilter()
}

func (m *Model) searchStatus() string {
	state := &m.issueSearch
	switch {
	case state.err != "":
		return "Search error: " + m.display(state.err)
	case state.term == "":
		return ""
	case !state.complete:
		return "Searching…"
	case m.project == "" && m.slice == allSlice:
		return ""
	case len(m.visibleIDs()) != 0:
		return ""
	}
	for _, id := range m.data.all {
		if _, matched := state.matches[id]; matched {
			return "Outside scope · Ctrl+g"
		}
	}
	return ""
}

func (m *Model) offFilter() bool {
	if m.selectedIssueID == "" {
		return false
	}
	if m.issueSearch.term != "" && !m.issueSearch.complete {
		return !slices.Contains(m.scopedIDs(), m.selectedIssueID)
	}
	return !slices.Contains(m.visibleIDs(), m.selectedIssueID)
}

func searchMatchLabel(fields []core.IssueMatchField) string {
	var labels []string
	for _, field := range fields {
		switch field {
		case core.IssueMatchID, core.IssueMatchTitle, core.IssueMatchAssignee, core.IssueMatchHolder,
			core.IssueMatchTag, core.IssueMatchDesc, core.IssueMatchAC, core.IssueMatchNote:
			labels = append(labels, string(field))
		}
	}
	if len(labels) == 0 {
		return ""
	}
	return "[" + strings.Join(labels, "/") + "]"
}
