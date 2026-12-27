package tui

import (
	"cmp"
	"container/list"
	"context"
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/report"
	"github.com/abevz/dibs/internal/watch"
	tea "github.com/charmbracelet/bubbletea"
)

// InteractiveSource is the read-only contract for the live board. Source
// remains the one-shot contract so the existing service needs no changes.
type InteractiveSource interface {
	GetStats(context.Context, report.Query) (report.Report, error)
	ListProjects(context.Context) ([]core.Project, error)
	ListIssuesWithFilters(context.Context, core.IssueListParams) ([]core.Issue, error)
	SearchIssues(context.Context, core.IssueSearchParams) (core.IssueSearchPage, error)
	ListReadyIssues(context.Context, string, string, []string) ([]core.Issue, error)
	RecentEvents(context.Context, int) (core.EventPage, error)
	WatchEvents(context.Context, string, int, int) (core.EventPage, error)
	GetIssue(context.Context, string) (core.Issue, *core.IssueLease, error)
	ListEvents(context.Context, string) ([]core.Event, error)
	ListNotes(context.Context, string) ([]core.Note, error)
	ListEvidence(context.Context, string) ([]core.Evidence, error)
	ListIssueLinks(context.Context, string) ([]core.ArtifactRef, error)
	ListArtifacts(context.Context, string) ([]core.Artifact, error)
	GetDiscussion(context.Context, string, string) (core.Discussion, error)
	ReadDiscussionRound(context.Context, string, string, string) (core.DiscussionRound, error)
}

const (
	dirtyDebounce  = 300 * time.Millisecond
	detailDebounce = 150 * time.Millisecond
	pollWaitMS     = 4000
	maxDetails     = 64
)

var validClipboardID = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*-[0-9]+$`)

type boardSnapshot struct {
	projects []core.Project
	byID     map[string]core.Issue
	all      []string
	ready    []string
	readySet map[string]bool
	copyIDs  map[string]string
	deps     depIndex
}

type detailKey struct {
	issueID string
	tab     detailTab
	viewer  string
}

type detailData struct {
	key             detailKey
	issue           core.Issue
	timeline        []TimelineItem
	evidence        []evidenceItem
	evidenceWarning string
	discussion      *core.Discussion
}

type dataCache struct {
	boardSnapshot
	details list.List
}

func (c *dataCache) detail(key detailKey) *list.Element {
	for entry := c.details.Front(); entry != nil; entry = entry.Next() {
		if entry.Value.(detailData).key == key {
			return entry
		}
	}
	return nil
}

func (c *dataCache) putDetail(data detailData) {
	if entry := c.detail(data.key); entry != nil {
		c.details.Remove(entry)
	}
	c.details.PushFront(data)
	if c.details.Len() > maxDetails {
		c.details.Remove(c.details.Back())
	}
}

func (c *dataCache) invalidate(ids map[string]bool) {
	for entry := c.details.Front(); entry != nil; {
		next := entry.Next()
		if ids == nil || ids[entry.Value.(detailData).key.issueID] {
			c.details.Remove(entry)
		}
		entry = next
	}
}

type liveState struct {
	cursor        string
	polling       bool
	refreshing    bool
	ready         bool
	dirty         map[string]bool
	dirtyReady    bool
	dirtyGen      uint64
	snapshotGen   uint64
	expiryPending bool
	fullPending   bool
	reanchor      bool
	nextResync    time.Time
	retryAt       time.Time
	retryDelay    time.Duration
	stale         string
	refreshGen    uint64
	faultGen      uint64
	cancelExpiry  context.CancelFunc
}

type snapshotMsg struct {
	data     boardSnapshot
	at       time.Time
	cursor   string
	anchored bool
	full     bool
	dirty    map[string]bool
	gen      uint64
	faultGen uint64
	err      string
}

type watchPageMsg struct {
	page     core.EventPage
	at       time.Time
	err      string
	reanchor bool
}

type detailDueMsg struct {
	key detailKey
	gen uint64
}

type detailMsg struct {
	data detailData
	gen  uint64
	err  string
}

type clockMsg time.Time
type dirtyDueMsg struct{ gen uint64 }
type expiryMsg struct {
	at  time.Time
	gen uint64
}
type retryMsg struct{ at time.Time }

func liveTimer(ctx context.Context, delay time.Duration, message func(time.Time) tea.Msg) tea.Cmd {
	return func() tea.Msg {
		timer := time.NewTimer(max(0, delay))
		defer timer.Stop()
		select {
		case t := <-timer.C:
			return message(t)
		case <-ctx.Done():
			return nil
		}
	}
}

func (m *Model) clock() tea.Cmd {
	return liveTimer(m.ctx, time.Second, func(at time.Time) tea.Msg { return clockMsg(at) })
}

func (m *Model) refresh(full bool) tea.Cmd {
	state := &m.live
	if state.refreshing || (!state.retryAt.IsZero() && m.now.Before(state.retryAt)) {
		state.fullPending = state.fullPending || full
		return nil
	}
	full = full || state.fullPending
	state.fullPending, state.refreshing = false, true
	state.refreshGen++
	dirty, gen, faultGen := state.dirty, state.refreshGen, state.faultGen
	state.dirty, state.dirtyReady, state.expiryPending = nil, false, false
	ctx, source := m.ctx, m.source
	anchor := !state.ready || state.reanchor
	return func() tea.Msg {
		msg := snapshotMsg{gen: gen, faultGen: faultGen, full: full, dirty: dirty, anchored: anchor}
		msg.data, msg.cursor, msg.err = fetchBoard(ctx, source, anchor)
		msg.at = time.Now()
		return msg
	}
}

func fetchBoard(ctx context.Context, source InteractiveSource, anchor bool) (boardSnapshot, string, string) {
	var cursor string
	if anchor {
		page, err := source.RecentEvents(ctx, watch.EventPageSize)
		if err != nil {
			return boardSnapshot{}, "", singleLine(err.Error())
		}
		// A newly started daemon has no event to anchor the first poll.
		// Omit since until there is an actual sequence to resume from.
		if len(page.Events) > 0 {
			cursor = page.NextSince
		}
	}
	projects, err := source.ListProjects(ctx)
	if err != nil {
		return boardSnapshot{}, "", singleLine(err.Error())
	}
	issues, err := source.ListIssuesWithFilters(ctx, core.IssueListParams{})
	if err != nil {
		return boardSnapshot{}, "", singleLine(err.Error())
	}
	ready, err := source.ListReadyIssues(ctx, "", "", nil)
	if err != nil {
		return boardSnapshot{}, "", singleLine(err.Error())
	}
	result := boardSnapshot{
		projects: slices.Clone(projects), byID: make(map[string]core.Issue, len(issues)),
		copyIDs: make(map[string]string), readySet: make(map[string]bool, len(ready)),
	}
	for i := range result.projects {
		result.projects[i].Key = singleLine(result.projects[i].Key)
		result.projects[i].Name = singleLine(result.projects[i].Name)
	}
	slices.SortFunc(result.projects, func(a, b core.Project) int {
		return cmp.Or(cmp.Compare(a.Key, b.Key), cmp.Compare(a.ID, b.ID))
	})
	for _, issue := range issues {
		if validClipboardID.MatchString(issue.ShortID) {
			result.copyIDs[issue.ID] = issue.ShortID
		}
		result.byID[issue.ID] = sanitizeIssue(issue)
		result.all = append(result.all, issue.ID)
	}
	for _, issue := range ready {
		if _, ok := result.byID[issue.ID]; !ok {
			// A newly created issue can enter Ready between the two reads.
			result.byID[issue.ID] = sanitizeIssue(issue)
			if validClipboardID.MatchString(issue.ShortID) {
				result.copyIDs[issue.ID] = issue.ShortID
			}
		}
		result.ready = append(result.ready, issue.ID)
		result.readySet[issue.ID] = true
	}
	result.deps = indexDeps(result.byID)
	return result, cursor, ""
}

func (m *Model) poll() tea.Cmd {
	if m.live.polling || !m.live.ready || m.live.stale != "" {
		return nil
	}
	m.live.polling = true
	source, ctx, cursor := m.source, m.ctx, m.live.cursor
	return func() tea.Msg {
		page, err := source.WatchEvents(ctx, cursor, watch.EventPageSize, pollWaitMS)
		msg := watchPageMsg{page: page, at: time.Now()}
		if err != nil {
			var apiErr *client.ClientError
			msg.err = singleLine(err.Error())
			msg.reanchor = cursor != "" && errors.As(err, &apiErr) && apiErr.Code == core.ErrValidationFailed
		}
		return msg
	}
}

func (m *Model) acceptPage(msg watchPageMsg) tea.Cmd {
	state := &m.live
	state.polling = false
	m.now = later(m.now, msg.at)
	if msg.err != "" {
		state.reanchor = state.reanchor || msg.reanchor
		return m.disconnected(msg.err)
	}
	if msg.page.NextSince != "" {
		state.cursor = msg.page.NextSince
	}
	var debounce tea.Cmd
	if len(msg.page.Events) > 0 {
		if state.dirty == nil {
			state.dirty = make(map[string]bool)
			state.dirtyGen++
			gen := state.dirtyGen
			debounce = liveTimer(m.ctx, dirtyDebounce, func(time.Time) tea.Msg { return dirtyDueMsg{gen} })
		}
		for _, event := range msg.page.Events {
			state.dirty[event.IssueID] = true
		}
	}
	return tea.Batch(debounce, m.poll())
}

func (m *Model) acceptSnapshot(msg snapshotMsg) tea.Cmd {
	state := &m.live
	if msg.gen != state.refreshGen {
		return nil
	}
	state.refreshing = false
	m.now = later(m.now, msg.at)
	if msg.err != "" {
		state.fullPending = true
		return m.disconnected(msg.err)
	}
	// An expired lease disappears from the daemon's active lease join.
	for id, issue := range msg.data.byID {
		old := m.data.byID[id]
		expiry, err := time.Parse(time.RFC3339, old.LeaseExpiresAt)
		if err == nil && !expiry.After(m.now) && issue.LeaseExpiresAt == "" &&
			issue.Version == old.Version && !terminalStatus(issue.Status) {
			issue.LeaseExpiresAt = old.LeaseExpiresAt
			msg.data.byID[id] = issue
		}
	}
	if m.picker != nil {
		m.picker.reconcile(m.data.projects, msg.data.projects)
	}
	m.data.boardSnapshot = msg.data
	state.snapshotGen++
	if msg.anchored {
		state.cursor, state.reanchor = msg.cursor, false
	}
	recovered := state.faultGen == msg.faultGen
	if recovered {
		state.stale, state.retryDelay, state.retryAt = "", 0, time.Time{}
	}
	if msg.full || !state.ready {
		state.nextResync = m.now.Add(m.interval)
	}
	state.ready = true

	// Reload only details covered by this refresh, or all details on resync.
	if msg.full {
		m.data.invalidate(nil)
	} else if len(msg.dirty) != 0 {
		m.data.invalidate(msg.dirty)
	}
	for id := range m.depPending {
		if msg.full || msg.dirty[id] {
			m.depPending[id] = 0
		}
	}
	search := m.startIssueSearch(true)
	m.ensureSelection()
	m.normalizeTab()
	var detail tea.Cmd
	if msg.full || msg.dirty[m.selectedIssueID] || m.detailRequested != m.currentDetailKey() {
		detail = m.requestDetail()
	}
	m.clampScroll()
	var pending tea.Cmd
	if (recovered || !m.now.Before(state.retryAt)) && (state.fullPending || state.dirtyReady || state.expiryPending) {
		pending = m.refresh(state.fullPending)
	}
	var stats tea.Cmd
	if m.stats != nil && m.stats.waiting {
		stats = m.requestProjectStats()
	}
	return tea.Batch(detail, pending, m.scheduleExpiry(), m.poll(), search, stats)
}

func (m *Model) disconnected(message string) tea.Cmd {
	state := &m.live
	state.faultGen++
	state.stale = message
	if m.now.Before(state.retryAt) {
		return nil
	}
	state.retryDelay = min(30*time.Second, max(2*time.Second, state.retryDelay*2))
	state.retryAt = m.now.Add(state.retryDelay)
	return liveTimer(m.ctx, state.retryDelay, func(at time.Time) tea.Msg { return retryMsg{at} })
}

func (m *Model) scheduleExpiry() tea.Cmd {
	if m.live.cancelExpiry != nil {
		m.live.cancelExpiry()
		m.live.cancelExpiry = nil
	}
	var next time.Time
	for _, issue := range m.data.byID {
		if issue.Holder == "" {
			continue
		}
		expires, err := time.Parse(time.RFC3339, issue.LeaseExpiresAt)
		if err == nil && expires.After(m.now) && (next.IsZero() || expires.Before(next)) {
			next = expires
		}
	}
	if next.IsZero() {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.live.cancelExpiry = cancel
	gen := m.live.snapshotGen
	return liveTimer(ctx, next.Sub(m.now), func(at time.Time) tea.Msg { return expiryMsg{at: at, gen: gen} })
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func (m *Model) requestDetail() tea.Cmd {
	key := m.currentDetailKey()
	m.requestGen++
	m.detailRequested, m.detailError, m.depError = key, "", ""
	if key.issueID == "" || !m.detailVisible() {
		m.detailRequested = detailKey{}
		return nil
	}
	if key.tab == depsTab {
		return nil
	}
	if key.tab == overviewTab {
		if entry := m.data.detail(detailKey{key.issueID, depsTab, key.viewer}); entry != nil {
			m.data.details.MoveToFront(entry)
			return nil
		}
		if m.depPending[key.issueID] != 0 {
			m.depPending[key.issueID] = m.requestGen
			return nil
		}
	}
	if entry := m.data.detail(cacheDetailKey(key)); entry != nil {
		m.data.details.MoveToFront(entry)
		return nil
	}
	gen := m.requestGen
	return liveTimer(m.ctx, detailDebounce, func(time.Time) tea.Msg { return detailDueMsg{key, gen} })
}

func (m *Model) loadDetail(msg detailDueMsg) tea.Cmd {
	if msg.gen != m.requestGen || msg.key != m.currentDetailKey() || msg.key.tab == depsTab {
		return nil
	}
	ctx, source := m.ctx, m.source
	issue, _ := m.depIssue(msg.key.issueID)
	return func() tea.Msg {
		data := detailData{key: msg.key}
		var err error
		switch msg.key.tab {
		case overviewTab:
			data.issue, _, err = source.GetIssue(ctx, msg.key.issueID)
			if err == nil {
				data.issue = sanitizeIssue(data.issue)
			}
		case evidenceTab:
			data.evidence, data.evidenceWarning, err = loadEvidence(ctx, source, msg.key.issueID)
		case briefTab, roundOneTab, roundTwoTab, roundThreeTab, synthesisTab:
			if issue.IssueType == core.DiscussionIssueType {
				var d core.Discussion
				d, err = source.GetDiscussion(ctx, msg.key.issueID, msg.key.viewer)
				if err == nil {
					d = sanitizeDiscussion(d)
					data.discussion = &d
				}
			}
		case historyTab:
			var events []core.Event
			var notes []core.Note
			events, err = source.ListEvents(ctx, msg.key.issueID)
			if err == nil {
				notes, err = source.ListNotes(ctx, msg.key.issueID)
			}
			if err == nil {
				data.timeline = BuildTimeline(events, notes, issue)
			}
		}
		result := detailMsg{data: data, gen: msg.gen}
		if err != nil {
			result.err = singleLine(err.Error())
		}
		return result
	}
}
