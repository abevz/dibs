package tui

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/watch"
	"github.com/aymanbagabas/go-osc52/v2"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type detailTab int

const (
	overviewTab detailTab = iota
	historyTab
	depsTab
	evidenceTab
	briefTab
	roundOneTab
	roundTwoTab
	roundThreeTab
	synthesisTab
)

type issueSlice int

const (
	activeSlice issueSlice = iota
	readySlice
	doneSlice
	discussionSlice
	allSlice
	waitingSlice
)

type scrollKey struct {
	issueID string
	tab     detailTab
}

type appState struct {
	width, height   int
	selectedIssueID string
	listAnchor      int
	tab             detailTab
	slice           issueSlice
	project         string
	query           string
	search          bool
	detailFocus     bool
	help            bool
	scroll          map[scrollKey]int
	evidenceCursor  map[string]int
	preview         *evidencePreview
	depCursor       map[string]string
	depExpanded     map[string]bool
	navStack        []navEntry
}

type Model struct {
	appState
	data     dataCache
	live     liveState
	picker   *projectPicker
	stats    *projectStatsModal
	statsGen uint64

	ctx      context.Context
	source   InteractiveSource
	viewer   string
	interval time.Duration
	now      time.Time
	wrap     bool
	footer   string
	copyTo   io.Writer
	opener   func(string) error
	styles   boardStyles

	requestGen      uint64
	detailRequested detailKey
	detailError     string
	depError        string
	depPending      map[string]uint64
	copying         bool
	feedback        string
	feedbackUntil   time.Time
	issueSearch     issueSearchState
}

type Options struct {
	Viewer   string
	Project  string
	Interval time.Duration
	Wrap     bool
	Footer   string
	CopyTo   io.Writer
	Opener   func(path string) error
	Renderer *lipgloss.Renderer
}

func NewModel(ctx context.Context, source InteractiveSource, options Options) *Model {
	interval := options.Interval
	if interval <= 0 {
		interval = watch.DefaultResyncInterval
	}
	if options.Opener == nil {
		options.Opener = openExternal
	}
	return &Model{
		appState: appState{
			width: 80, height: 24, project: singleLine(options.Project),
			scroll: make(map[scrollKey]int), depCursor: make(map[string]string),
			depExpanded:    make(map[string]bool),
			evidenceCursor: make(map[string]int),
		},
		ctx: ctx, source: source, interval: interval, now: time.Now(),
		viewer:     ResolveViewer(options.Viewer, ""),
		depPending: make(map[string]uint64),
		wrap:       options.Wrap, footer: singleLine(options.Footer), copyTo: options.CopyTo,
		opener: options.Opener,
		styles: newBoardStyles(options.Renderer, options.Wrap),
	}
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.refresh(true), m.clock())
}

func (m *Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.preview != nil {
			m.layoutPreview()
		}
		if m.stats != nil && len(m.stats.rows) != 0 {
			m.layoutStats()
		}
		m.clampScroll()
		if m.detailVisible() && m.detailRequested != m.currentDetailKey() {
			cmd = m.requestDetail()
		}
	case tea.KeyMsg:
		cmd = m.key(msg)
	case projectStatsMsg:
		m.acceptProjectStats(msg)
	case issueSearchDueMsg:
		cmd = m.searchIssuePage(msg.gen, "")
	case issueSearchPageMsg:
		cmd = m.acceptIssueSearchPage(msg)
	case clockMsg:
		m.now = later(m.now, time.Time(msg))
		m.ensureSelection()
		m.clampScroll()
		if m.live.ready && m.live.stale == "" && !m.live.refreshing && !m.now.Before(m.live.nextResync) {
			cmd = m.refresh(true)
		}
		cmd = tea.Batch(cmd, m.clock())
	case snapshotMsg:
		cmd = m.acceptSnapshot(msg)
	case watchPageMsg:
		cmd = m.acceptPage(msg)
	case dirtyDueMsg:
		if m.live.dirty != nil && msg.gen == m.live.dirtyGen {
			m.live.dirtyReady = true
			if !m.live.refreshing {
				cmd = m.refresh(false)
			}
		}
	case expiryMsg:
		m.now = later(m.now, msg.at)
		if msg.gen == m.live.snapshotGen {
			m.live.expiryPending = true
			if !m.live.refreshing {
				cmd = m.refresh(false)
			}
		}
	case retryMsg:
		m.now = later(m.now, msg.at)
		if m.live.stale != "" && !m.now.Before(m.live.retryAt) {
			cmd = m.refresh(true)
		}
	case detailDueMsg:
		cmd = m.loadDetail(msg)
	case detailMsg:
		if msg.gen == m.requestGen && msg.data.key == m.currentDetailKey() {
			m.detailError = msg.err
			if msg.err == "" {
				msg.data.key = cacheDetailKey(msg.data.key)
				m.data.putDetail(msg.data)
				cmd = m.syncDetail()
			}
			// A resync briefly removes cached details. Reconcile only once
			// the replacement arrives so an unchanged preview keeps its place.
			if m.preview != nil && (msg.err != "" || m.preview.target != m.selectedTarget()) {
				m.preview = nil
			}
		}
	case missingDepMsg:
		m.acceptMissingDependency(msg)
		cmd = m.syncDetail()
	case evidenceFileMsg:
		if m.detailFocus && m.tab == evidenceTab && m.requestGen == msg.gen && m.selectedTarget() == msg.target {
			if msg.preview != nil {
				m.preview = msg.preview
				m.layoutPreview()
				m.scroll[m.currentScrollKey()] = 0
				m.feedback = ""
			} else {
				m.showFeedback(msg.feedback)
			}
		}
	case copyMsg:
		m.now = later(m.now, msg.at)
		m.copying = false
		m.showFeedback(msg.text)
	}
	if m.preview != nil && (!m.detailFocus || m.tab != evidenceTab) {
		m.preview = nil
	}
	return m, cmd
}

func (m *Model) showFeedback(text string) {
	m.feedback = text
	m.feedbackUntil = m.now.Add(2 * time.Second)
}

func (m *Model) key(msg tea.KeyMsg) tea.Cmd {
	if m.stats != nil {
		return m.projectStatsKey(msg.String())
	}
	if m.picker != nil {
		return m.projectPickerKey(msg)
	}
	key := msg.String()
	if m.search {
		switch key {
		case "esc", "enter":
			m.search = false
			m.detailFocus = false
		case "ctrl+g":
			return m.widenIssueSearch()
		case "backspace", "ctrl+h":
			_, size := utf8.DecodeLastRuneInString(m.query)
			m.query = m.query[:len(m.query)-size]
		default:
			if msg.Type == tea.KeyRunes {
				m.query += singleLine(string(msg.Runes))
			} else if msg.Type == tea.KeySpace {
				m.query += " "
			}
		}
		return tea.Batch(m.startIssueSearch(false), m.afterFilter())
	}
	if key == "q" || key == "ctrl+c" {
		m.cancelIssueSearch()
		return tea.Quit
	}
	if m.help {
		if key == "?" || key == "esc" {
			m.help = false
		}
		return nil
	}
	if m.detailFocus && m.tab == evidenceTab {
		switch key {
		case "enter":
			if m.preview == nil {
				return m.openEvidence(false)
			}
			return nil
		case "o":
			return m.openEvidence(true)
		case "y":
			target := m.selectedTarget()
			if m.preview != nil {
				target = m.preview.target
			}
			path := target.path
			if target.linked && path == "" {
				path = target.id
			}
			if path != "" {
				return m.copyText(path, "Copied path")
			}
		case "esc", "backspace", "ctrl+h":
			if m.preview != nil {
				m.preview = nil
				return nil
			}
		}
	}
	switch key {
	case "1", "2", "3", "4", "5", "6":
		m.slice = issueSlice(key[0] - '1')
		if m.slice == discussionSlice && !m.detailFocus {
			ids := m.visibleIDs()
			if len(ids) != 0 && !slices.Contains(ids, m.selectedIssueID) {
				m.selectedIssueID = ids[0]
			}
		}
		return m.afterFilter()
	case "p":
		m.openProjectPicker()
		return nil
	case "s":
		return m.openProjectStats()
	case "/":
		m.search = true
		m.detailFocus = false
		return nil
	case "?":
		m.help = true
		return nil
	case "r":
		return m.refresh(true)
	case "ctrl+g":
		return m.widenIssueSearch()
	case "tab":
		if m.wide() {
			m.detailFocus = !m.detailFocus
			return m.syncDetail()
		}
	case "enter":
		if m.detailFocus && m.tab == depsTab {
			return m.activateDependency(true)
		}
		if m.selectedIssueID != "" {
			m.detailFocus = true
			return m.syncDetail()
		}
	case "esc":
		if m.detailFocus {
			m.detailFocus = false
			return nil
		}
		if m.query != "" {
			m.query = ""
			return tea.Batch(m.startIssueSearch(false), m.afterFilter())
		}
	case " ":
		if m.detailFocus && m.tab == depsTab {
			return m.activateDependency(false)
		}
	case "backspace":
		if m.detailFocus && len(m.navStack) > 0 {
			return m.backDependency()
		}
	case "[", "]", "left", "right", "h", "l":
		if !m.detailFocus && key != "[" && key != "]" {
			return nil
		}
		tabs := m.detailTabs()
		position := max(0, slices.Index(tabs, m.tab))
		step := 1
		if key == "[" || key == "left" || key == "h" {
			step = len(tabs) - 1
		}
		m.tab = tabs[(position+step)%len(tabs)]
		return m.syncDetail()
	case "y":
		id := m.data.copyIDs[m.selectedIssueID]
		return m.copyText(id, fmt.Sprintf("Copied %s", id))
	case "j", "down", "k", "up", "g", "G", "pgdown", "pgup", "ctrl+d", "ctrl+u":
		return m.move(key)
	}
	return nil
}

func (m *Model) afterFilter() tea.Cmd {
	m.ensureSelection()
	return m.syncDetail()
}

func (m *Model) syncDetail() tea.Cmd {
	m.normalizeTab()
	m.clampScroll()
	if m.currentDetailKey() != m.detailRequested {
		return m.requestDetail()
	}
	return nil
}

func (m *Model) matchesProject(project core.Project) bool {
	return m.project != "" && (m.project == project.Key || m.project == project.ID)
}

func (m *Model) projectKey(id string) string {
	for _, project := range m.data.projects {
		if project.ID == id {
			return project.Key
		}
	}
	// The internal ID is never used as a fallback display value.
	return "—"
}

func (m *Model) visibleIDs() []string {
	ids := m.scopedIDs()
	if m.issueSearch.term != "" {
		ids = slices.DeleteFunc(ids, func(id string) bool {
			_, matched := m.issueSearch.matches[id]
			return !matched
		})
	}
	return ids
}

func (m *Model) scopedIDs() []string {
	var ids []string
	switch m.slice {
	case readySlice:
		ids = m.data.ready
	default:
		ids = m.data.all
	}
	projectID := ""
	if m.project != "" {
		for _, project := range m.data.projects {
			if m.matchesProject(project) {
				projectID = project.ID
				break
			}
		}
		if projectID == "" {
			return nil
		}
	}

	result := make([]string, 0, len(ids))
	for _, id := range ids {
		issue := m.data.byID[id]
		if projectID != "" && issue.ProjectID != projectID {
			continue
		}
		switch m.slice {
		case activeSlice:
			if !activeLease(issue, m.now) && !staleLease(issue, m.now) {
				continue
			}
		case waitingSlice:
			if !issue.WaitingForOwner {
				continue
			}
		case discussionSlice:
			if issue.IssueType != core.DiscussionIssueType {
				continue
			}
		case doneSlice:
			if !terminalStatus(issue.Status) {
				continue
			}
		}
		result = append(result, id)
	}
	if m.slice == doneSlice {
		slices.SortFunc(result, func(a, b string) int {
			return cmp.Or(cmp.Compare(m.data.byID[b].UpdatedAt, m.data.byID[a].UpdatedAt), cmp.Compare(a, b))
		})
	}
	return result
}

func activeLease(issue core.Issue, now time.Time) bool {
	return issue.Holder != "" && watch.LeaseActive(issue.LeaseExpiresAt, now)
}

func staleLease(issue core.Issue, now time.Time) bool {
	if terminalStatus(issue.Status) || activeLease(issue, now) {
		return false
	}
	expires, err := time.Parse(time.RFC3339, issue.LeaseExpiresAt)
	return issue.Status == "in_progress" || err == nil && !expires.After(now)
}

func terminalStatus(status string) bool { return status == "done" || status == "cancelled" }

func (m *Model) ensureSelection() {
	ids := m.visibleIDs()
	if m.selectedIssueID == "" && len(ids) != 0 {
		m.selectedIssueID = ids[0]
	}
	if index := slices.Index(ids, m.selectedIssueID); index >= 0 {
		m.listAnchor = index
	}
}

func (m *Model) move(key string) tea.Cmd {
	step := 1
	size := m.geometry().bodyHeight
	switch key {
	case "k", "up":
		step = -1
	case "pgup", "ctrl+u":
		step = -max(1, size-2)
	case "pgdown", "ctrl+d":
		step = max(1, size-2)
	}
	if m.detailFocus {
		if m.tab == depsTab {
			m.moveDependency(key, step, size)
			return nil
		}
		if m.tab == evidenceTab && m.preview == nil {
			m.moveEvidence(key, step)
			return nil
		}
		scroll := m.currentScrollKey()
		offset := m.scroll[scroll] + step
		switch key {
		case "g":
			offset = 0
		case "G":
			offset = m.maxDetailOffset()
		}
		m.scroll[scroll] = clamp(offset, m.maxDetailOffset())
		return nil
	}
	ids := m.visibleIDs()
	if len(ids) == 0 {
		return nil
	}
	index := slices.Index(ids, m.selectedIssueID)
	switch {
	case key == "g":
		index = 0
	case key == "G":
		index = len(ids) - 1
	case index >= 0:
		index += step
	case step < 0:
		index = m.listAnchor + step
	default:
		index = m.listAnchor + step - 1
	}
	m.listAnchor = clamp(index, len(ids)-1)
	m.selectedIssueID = ids[m.listAnchor]
	return m.syncDetail()
}

func (m *Model) wide() bool          { return m.width >= 110 }
func (m *Model) detailVisible() bool { return m.wide() || m.detailFocus }

func (m *Model) currentDetailKey() detailKey {
	return detailKey{issueID: m.selectedIssueID, tab: m.tab, viewer: m.viewer}
}

func (m *Model) currentScrollKey() scrollKey {
	return scrollKey{issueID: m.selectedIssueID, tab: m.tab}
}

func (m *Model) clampScroll() {
	key := m.currentScrollKey()
	// Keep the stored position while an async detail reply is pending.
	if m.scroll[key] > 0 && m.geometry().bodyHeight > 0 && (m.tab == depsTab || m.data.detail(cacheDetailKey(m.currentDetailKey())) != nil) {
		m.scroll[key] = clamp(m.scroll[key], m.maxDetailOffset())
	}
}

func clamp(value, upper int) int { return min(max(0, upper), max(0, value)) }

type copyMsg struct {
	text string
	at   time.Time
}

func (m *Model) copyText(value, text string) tea.Cmd {
	if value == "" || m.copyTo == nil || m.copying {
		return nil
	}
	m.copying = true
	out := m.copyTo
	return func() tea.Msg {
		_, err := osc52.New(value).WriteTo(out)
		if err != nil {
			text = "Clipboard write failed"
		}
		return copyMsg{text, time.Now()}
	}
}
