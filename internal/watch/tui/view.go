package tui

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/untrusted"
	"github.com/abevz/dibs/internal/watch"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type boardStyles struct {
	focus, muted, key, selected, title, good, warning, badge, activeTab lipgloss.Style
}

func newBoardStyles(renderer *lipgloss.Renderer, wrap bool) boardStyles {
	if renderer == nil {
		renderer = lipgloss.DefaultRenderer()
	}
	base := renderer.NewStyle()
	plain := boardStyles{base, base, base, base, base, base, base, base, base}
	if _, noColor := os.LookupEnv("NO_COLOR"); noColor || wrap {
		return plain
	}
	accent := lipgloss.AdaptiveColor{Light: "#165DAD", Dark: "#82BAFF"}
	muted := lipgloss.AdaptiveColor{Light: "#626C7C", Dark: "#9AA9BC"}
	onAccent := lipgloss.AdaptiveColor{Light: "#FFFFFF", Dark: "#12223A"}
	return boardStyles{
		focus: base.Foreground(accent),
		muted: base.Foreground(muted),
		key:   base.Foreground(accent).Bold(true),
		selected: base.Foreground(lipgloss.AdaptiveColor{Light: "#174983", Dark: "#D3E5FF"}).
			Background(lipgloss.AdaptiveColor{Light: "#E1EFFD", Dark: "#283B56"}).Bold(true),
		title:     base.Bold(true),
		good:      base.Foreground(lipgloss.AdaptiveColor{Light: "#176343", Dark: "#84DBA6"}).Bold(true),
		warning:   base.Foreground(lipgloss.AdaptiveColor{Light: "#845800", Dark: "#F1BE68"}).Bold(true),
		badge:     base.Foreground(accent),
		activeTab: base.Foreground(onAccent).Background(accent).Bold(true),
	}
}

type boardGeometry struct {
	listWidth, detailWidth int
	bodyHeight             int
	noticeRows             int
}

func (m *Model) geometry() boardGeometry {
	g := boardGeometry{listWidth: m.width, detailWidth: m.width}
	if m.wide() {
		g.listWidth = m.width * 4 / 10
		g.detailWidth = m.width - g.listWidth
	}
	rows := m.height
	if m.wrap && m.width > 0 {
		template := strings.Split(untrusted.WrapWithID("x", strings.Repeat("0", 32)), "\n")
		if m.width < max(ansi.StringWidth(template[1]), ansi.StringWidth(template[3])) {
			return g
		}
		g.noticeRows = strings.Count(ansi.Wrap(template[0], m.width, ""), "\n") + 1
		rows -= g.noticeRows + 2
	}
	if m.footer != "" {
		rows--
	}
	// Three header lines, one key bar, and five pane chrome lines:
	// borders, pane title, divider, and a scroll indicator.
	g.bodyHeight = max(0, rows-9)
	return g
}

func (m *Model) modalHeight(g boardGeometry) int {
	if !m.wrap {
		return m.height
	}
	if g.noticeRows == 0 {
		return 0
	}
	return m.height - g.noticeRows - 2
}

func (m *Model) View() string {
	g := m.geometry()
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	if m.picker != nil || m.stats != nil {
		rows := m.modalHeight(g)
		if rows < 1 {
			return ansi.Truncate("Enlarge terminal to show the board.", m.width, "")
		}
		if m.stats != nil {
			return m.frame(m.projectStatsView())
		}
		return m.frame(m.projectPickerView(rows))
	}
	if m.width < 30 || g.bodyHeight < 1 {
		return ansi.Truncate("Enlarge terminal to show the board.", m.width, "")
	}
	header := m.header()
	var rows []string
	switch {
	case m.help:
		rows = m.pane(m.width, g.bodyHeight, "Keyboard shortcuts", m.helpLines(m.width-2), 0, true)
	case m.wide():
		left := m.listPane(g)
		right := m.detailPane(g)
		for i := range left {
			rows = append(rows, left[i]+right[i])
		}
	case m.detailFocus:
		rows = m.detailPane(g)
	default:
		rows = m.listPane(g)
	}
	lines := append(header, rows...)
	lines = append(lines, m.keyBar())
	if m.footer != "" {
		lines = append(lines, m.styles.muted.Render(ansi.Truncate(m.display(m.footer), m.width, "…")))
	}
	return m.frame(strings.Join(lines, "\n"))
}

func (m *Model) frame(frame string) string {
	if !m.wrap {
		return frame
	}
	parts := strings.SplitN(untrusted.WrapWithID(ansi.Strip(frame), untrusted.NewID()), "\n", 2)
	return ansi.Wrap(parts[0], m.width, "") + "\n" + parts[1]
}

func (m *Model) display(text string) string {
	if m.wrap {
		return untrusted.Sanitize(text)
	}
	return text
}

func (m *Model) header() []string {
	status := m.styles.good.Render("● LIVE")
	switch {
	case m.live.stale != "":
		status = m.styles.warning.Render("▲ STALE")
		if m.now.Before(m.live.retryAt) {
			status += m.styles.muted.Render(" · retry in " + m.live.retryAt.Sub(m.now).Round(time.Second).String())
		}
	case !m.live.ready:
		status = m.styles.muted.Render("Connecting…")
	}
	project := m.project
	if project == "" {
		project = allProjectsLabel
	} else {
		for _, option := range m.data.projects {
			if m.matchesProject(option) {
				project = option.Key
				break
			}
		}
	}
	available := m.width - ansi.StringWidth(status) - 1
	left := ansi.Truncate("dibs watch  /  "+m.display(project), available, "…")
	top := left + strings.Repeat(" ", max(1, m.width-ansi.StringWidth(left)-ansi.StringWidth(status))) + status
	var slicesBar []string
	for i, name := range []string{"1:Active", "2:Ready", "3:Done", "4:Disc", "5:All", "6:Owner"} {
		if issueSlice(i) == m.slice {
			name = m.styles.activeTab.Render("[" + name + "]")
		} else {
			name = m.styles.muted.Render(name)
		}
		slicesBar = append(slicesBar, name)
	}
	query := m.query
	if m.search {
		query += "▏"
	}
	if query == "" {
		query = "—"
	}
	search := "Search: " + m.display(query)
	if m.feedback != "" && m.now.Before(m.feedbackUntil) && !m.search {
		search = m.display(m.feedback) + "  ·  " + search
	} else if status := m.searchStatus(); status != "" {
		search = status + " · " + search
	} else if m.live.stale != "" && !m.search && m.query == "" {
		search = m.display(m.live.stale)
	}
	return []string{top, ansi.Truncate(strings.Join(slicesBar, "  "), m.width, "…"), ansi.Truncate(search, m.width, "…")}
}

func (m *Model) keyBar() string {
	bindings := [][2]string{{"Enter", "open"}, {"j/k", "move"}, {"Tab", "focus"}, {"p", "project"}, {"/", "search"},
		{"y", "copy"}, {"r", "refresh"}, {"?", "help"}, {"q", "quit"}}
	if m.detailFocus {
		bindings = [][2]string{{"Esc", "back"}, {"←/→ or [/]", "tabs"}, {"j/k", "scroll"}, {"PgUp/Dn", "page"},
			{"g/G", "ends"}, {"y", "copy"}, {"?", "help"}, {"q", "quit"}}
	}
	if m.detailFocus && m.tab == depsTab {
		bindings = [][2]string{{"←/→ or [/]", "tabs"}, {"Space", "expand"}, {"Enter", "jump"}, {"Backspace", "back"}, {"j/k", "move"}, {"?", "help"}}
	}
	if m.detailFocus && m.tab == evidenceTab {
		bindings = [][2]string{{"Enter", "preview/open"}, {"o", "open"}, {"y", "copy path"}, {"j/k", "select"}, {"Esc", "back"}, {"←/→", "tabs"}, {"?", "help"}}
		if m.preview != nil {
			bindings = [][2]string{{"Esc/Backspace", "back"}, {"j/k", "scroll"}, {"o", "open"}, {"y", "copy path"}, {"PgUp/Dn", "page"}, {"g/G", "ends"}}
		}
	}
	if m.search {
		bindings = [][2]string{{"Enter", "apply"}, {"Esc", "exit search"}, {"Backspace", "delete"}}
	}
	if m.help {
		bindings = [][2]string{{"Esc / ?", "close help"}}
	}
	if !m.search && !m.help {
		bindings = append([][2]string{{"s", "stats"}}, bindings...)
	}
	items := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		items = append(items, m.styles.key.Render(binding[0])+" "+m.styles.muted.Render(binding[1]))
	}
	return ansi.Truncate(strings.Join(items, "  "), m.width, "…")
}

func (m *Model) helpLines(width int) []string {
	text := "1–6 slices (6: waiting for owner) · p project · s stats · / search · Esc clears search\n" +
		"Enter open · Esc back · Tab split focus · [ / ] detail tabs\n" +
		"Detail focus: ←/→ or h/l change tabs\n" +
		"Stats: ←/→ period · Enter scope to project · Esc/s close\n" +
		"Deps: Space expand · Enter jump · Backspace back\n" +
		"Evidence: Enter preview/open · o open · y copy path · j/k select · Esc back\n" +
		"Preview: j/k scroll · Esc or Backspace returns to Evidence\n" +
		"j/k or ↑/↓ move or scroll · g/G top or bottom\n" +
		"PgUp/PgDn or Ctrl+u/Ctrl+d page\n" +
		"y copy issue ID · r refresh · ? help · q/Ctrl+c quit"
	return strings.Split(ansi.Wrap(text, width, ""), "\n")
}

func (m *Model) pane(width, height int, title string, lines []string, offset int, focused bool) []string {
	border := lipgloss.RoundedBorder()
	style := m.styles.muted
	if focused {
		style = m.styles.focus
	}
	inner := width - 2
	horizontal := strings.Repeat(border.Top, inner)
	edge := style.Render(border.Left)
	boxLine := func(text string) string {
		return edge + text + strings.Repeat(" ", max(0, inner-ansi.StringWidth(text))) + edge
	}
	result := []string{
		style.Render(border.TopLeft + horizontal + border.TopRight),
		boxLine(ansi.Truncate(title, inner, "…")),
		boxLine(m.styles.muted.Render(horizontal)),
	}
	offset = clamp(offset, len(lines)-height)
	end := min(len(lines), offset+height)
	for _, line := range lines[offset:end] {
		result = append(result, boxLine(line))
	}
	for i := end - offset; i < height; i++ {
		result = append(result, boxLine(""))
	}
	indicator := ""
	if len(lines) > height {
		indicator = fmt.Sprintf(" %d–%d of %d", offset+1, end, len(lines))
		if end < len(lines) {
			indicator += "  ↓ more"
		}
	}
	result = append(result, boxLine(m.styles.muted.Render(ansi.Truncate(indicator, inner, "…"))),
		style.Render(border.BottomLeft+horizontal+border.BottomRight))
	return result
}

func (m *Model) listPane(g boardGeometry) []string {
	ids := m.visibleIDs()
	rows := make([]string, 0, len(ids))
	for _, id := range ids {
		issue := m.data.byID[id]
		lane, style := m.lane(issue)
		cursor := "  "
		if id == m.selectedIssueID {
			cursor = "▸ "
		}
		label := cursor + m.display(issue.ShortID)
		if id == m.selectedIssueID {
			label = m.styles.selected.Render(label)
		}
		badges := " " + style.Render("["+m.display(lane)+"]") + " " + m.styles.badge.Render(fmt.Sprintf("P%d", issue.Priority))
		if issue.IssueType != "" {
			kind := issue.IssueType
			if kind == core.DiscussionIssueType {
				kind = ""
			}
			if kind != "" {
				badges += " " + m.styles.badge.Render(m.display(kind))
			}
		}
		if issue.IssueType == core.DiscussionIssueType {
			if phase := m.discussionBadge(id); phase != "" {
				badges += " " + m.styles.badge.Render("["+phase+"]")
			}
		}
		row := label
		if match := searchMatchLabel(m.issueSearch.matches[id]); match != "" {
			row += " " + m.styles.badge.Render(match)
		}
		row += badges + " " + m.display(issue.Title)
		if m.slice == discussionSlice && issue.UpdatedAt != "" && ansi.StringWidth(row+"  "+m.display(issue.UpdatedAt)) <= g.listWidth-2 {
			row += "  " + m.styles.muted.Render(m.display(issue.UpdatedAt))
		}
		rows = append(rows, ansi.Truncate(row, g.listWidth-2, "…"))
	}
	if len(rows) == 0 {
		text := "No matching issues."
		if !m.live.ready {
			text = "Loading issues…"
		}
		if status := m.searchStatus(); status != "" {
			text = status
		}
		rows = append(rows, ansi.Truncate(" "+text, g.listWidth-2, "…"))
	}
	offset := max(0, slices.Index(ids, m.selectedIssueID)-g.bodyHeight+1)
	title := fmt.Sprintf(" List · %d", len(ids))
	if m.issueSearch.term != "" && !m.issueSearch.complete {
		title = " List"
	}
	if m.slice == waitingSlice {
		title = fmt.Sprintf(" WAITING FOR OWNER · %d", len(ids))
	}
	if !m.detailFocus {
		title += "  ▸"
	}
	return m.pane(g.listWidth, g.bodyHeight, m.styles.title.Render(title), rows, offset, !m.detailFocus)
}

func (m *Model) lane(issue core.Issue) (string, lipgloss.Style) {
	if terminalStatus(issue.Status) {
		return "DONE", m.styles.muted
	}
	if issue.IssueType == core.DiscussionIssueType {
		return "DISC", m.styles.badge
	}
	if activeLease(issue, m.now) {
		return "ACTIVE " + watch.Remaining(issue.LeaseExpiresAt, m.now), m.styles.good
	}
	if staleLease(issue, m.now) {
		since := issue.LeaseExpiresAt
		if since == "" {
			since = issue.UpdatedAt
		}
		if since != "" {
			return "STALE " + watch.Age(since, m.now), m.styles.warning
		}
		return "STALE", m.styles.warning
	}
	if issue.WaitingForOwner {
		return "OWNER", m.styles.warning
	}
	if issue.DispatchBlock != nil {
		return "SUPPRESSED", m.styles.warning
	}
	if m.data.readySet[issue.ID] {
		return "READY", m.styles.good
	}
	if issue.Blocked {
		return "BLOCKED", m.styles.warning
	}
	return strings.ToUpper(issue.Status), m.styles.badge
}

func (m *Model) detailPane(g boardGeometry) []string {
	var tabs []string
	for _, tab := range m.detailTabs() {
		label := tabLabels[tab]
		if tab == m.tab {
			label = m.styles.activeTab.Render("[" + label + "]")
		}
		tabs = append(tabs, label)
	}
	if m.offFilter() {
		tabs = append(tabs, m.styles.warning.Render("[off-filter]"))
	}
	title := " " + strings.Join(tabs, "  ")
	if m.detailFocus {
		title += "  ▸"
	}
	lines, offset := m.detailContent(g.detailWidth - 2)
	return m.pane(g.detailWidth, g.bodyHeight, title, lines, offset, m.detailFocus)
}

func (m *Model) maxDetailOffset() int {
	g := m.geometry()
	if g.bodyHeight == 0 || g.detailWidth < 4 {
		return 0
	}
	return max(0, len(m.detailLines(g.detailWidth-2))-g.bodyHeight)
}

func (m *Model) detailLines(width int) []string {
	lines, _ := m.detailContent(width)
	return lines
}

func (m *Model) detailContent(width int) ([]string, int) {
	if width < 4 || m.selectedIssueID == "" {
		return []string{" Select an issue."}, 0
	}
	offset := m.scroll[m.currentScrollKey()]
	if m.tab == depsTab {
		lines, rows := m.depLines(width)
		index := slices.IndexFunc(rows, func(row depPosition) bool { return row.row.key == m.depCursor[m.selectedIssueID] })
		return lines, m.depOffset(rows, max(0, index), offset, m.geometry().bodyHeight)
	}
	if m.tab == evidenceTab && m.preview != nil {
		return m.preview.lines, offset
	}
	var lines []string
	wrapText := func(text string) []string {
		wrapped := ansi.Wrap(m.display(text), width-1, "")
		return strings.Split(ansi.Hardwrap(wrapped, width-1, true), "\n")
	}
	add := func(style lipgloss.Style, text string) {
		for _, line := range wrapText(text) {
			lines = append(lines, " "+style.Render(line))
		}
	}
	section := func(label string) {
		lines = append(lines, "")
		add(m.styles.title, label)
		add(m.styles.muted, strings.Repeat("─", min(width-1, ansi.StringWidth(label))))
	}
	meta := func(label, value string) {
		if value == "" {
			value = "—"
		}
		for _, line := range wrapText(label + ": " + value) {
			prefix, rest, found := strings.Cut(line, ": ")
			if found && prefix == label {
				line = m.styles.muted.Render(prefix+": ") + rest
			}
			lines = append(lines, " "+line)
		}
	}

	issue, known := m.depIssue(m.selectedIssueID)
	entry := m.data.detail(m.currentDetailKey())
	if entry != nil && m.tab == overviewTab {
		issue = entry.Value.(detailData).issue
	}
	if known || issue.ID != "" {
		add(m.styles.title, issue.ShortID+"  "+issue.Title)
	}
	if m.detailError != "" {
		add(m.styles.warning, m.detailError)
	}
	if discussionTab(m.tab) {
		if d := m.discussionDetail(m.selectedIssueID); d != nil {
			m.renderDiscussion(d, add, meta, section)
		} else if m.detailError == "" {
			add(m.styles.muted, "Loading discussion…")
		}
		return lines, offset
	}
	if m.tab == evidenceTab {
		if entry == nil {
			if m.detailError == "" {
				add(m.styles.muted, "Loading evidence…")
			}
			return lines, 0
		}
		items, index := m.evidenceSelection()
		if warning := entry.Value.(detailData).evidenceWarning; warning != "" {
			add(m.styles.warning, warning)
		} else if len(items) == 0 {
			add(m.styles.muted, "No evidence or linked artifacts.")
		}
		offset = 0
		for i, item := range items {
			if i == 0 || item.target.linked != items[i-1].target.linked {
				if item.target.linked {
					section("Linked Artifacts")
				} else {
					section("Evidence")
				}
			} else {
				lines = append(lines, "")
			}
			first := len(lines)
			style, marker := m.styles.badge, "  "
			switch {
			case i == index && m.detailFocus:
				style, marker = m.styles.selected, "▸ "
			case item.status == "PASS":
				style = m.styles.good
			case item.status == "FAIL":
				style = m.styles.warning
			}
			add(style, marker+item.header)
			for _, field := range item.fields {
				meta(field[0], field[1])
			}
			if i == index {
				offset = min(first, max(0, len(lines)-m.geometry().bodyHeight))
			}
		}
		return lines, offset
	}
	if m.tab == historyTab {
		if entry == nil {
			if m.detailError == "" {
				add(m.styles.muted, "Loading history…")
			}
			return lines, offset
		}
		items := entry.Value.(detailData).timeline
		if len(items) == 0 {
			add(m.styles.muted, "No history.")
		}
		for _, item := range items {
			lines = append(lines, "")
			if item.AttemptHead {
				add(m.styles.badge, "╭─ "+item.Attempt)
			}
			if item.Heartbeats > 0 {
				add(m.styles.muted, fmt.Sprintf("│ %d heartbeats collapsed", item.Heartbeats))
			}
			if item.Kind != "" && !(heartbeatEvent(item.Kind) && item.Heartbeats > 0 && item.Correction == "") {
				label := item.At + "  " + item.Kind
				if item.Actor != "" {
					label += "  ·  " + item.Actor
				}
				if item.Attempt != "" && !item.AttemptHead {
					label = "│ " + label + "  ·  " + item.Attempt
				}
				add(m.styles.title, label)
			}
			if item.Body != "" {
				if strings.HasPrefix(item.Body, "HANDOFF:") {
					add(m.styles.badge, item.Body)
				} else {
					add(lipgloss.Style{}, item.Body)
				}
			}
			if item.Correction != "" {
				add(m.styles.warning, item.Correction)
			}
		}
		return lines, offset
	}

	if !known && entry == nil {
		add(m.styles.muted, "Issue is outside the current snapshot.")
		return lines, offset
	}
	laneIssue := issue
	if current, ok := m.data.byID[m.selectedIssueID]; ok {
		laneIssue = current
	}
	lane, _ := m.lane(laneIssue)
	meta("Status", laneIssue.Status+" ["+lane+"]")
	meta("Priority", fmt.Sprintf("P%d", issue.Priority))
	meta("Project", m.projectKey(issue.ProjectID))
	meta("Type", issue.IssueType)
	meta("Assignee", issue.Assignee)
	meta("Holder", laneIssue.Holder)
	if activeLease(laneIssue, m.now) {
		meta("Active lease TTL", watch.Remaining(laneIssue.LeaseExpiresAt, m.now))
		if issue.LeasePID > 0 || issue.LeaseHost != "" {
			meta("Process (advisory)", fmt.Sprintf("%d@%s", issue.LeasePID, issue.LeaseHost))
		}
	}
	if laneIssue.DispatchBlock != nil {
		add(m.styles.warning, "Dispatch suppressed: "+laneIssue.DispatchBlock.Summary)
	}
	meta("Version", fmt.Sprint(issue.Version))
	meta("Created", issue.CreatedAt)
	meta("Updated", issue.UpdatedAt)
	meta("Closed", issue.ClosedAt)
	meta("Tags", strings.Join(issue.Tags, ", "))
	section("Description")
	add(lipgloss.Style{}, emptyText(issue.Description))
	section("Acceptance criteria")
	add(lipgloss.Style{}, emptyText(issue.AcceptanceCriteria))
	section("Last handoff")
	if issue.LastHandoff != nil {
		meta("Author", issue.LastHandoff.Author)
		meta("Reason", issue.LastHandoff.Reason)
		meta("Attempt", issue.LastHandoff.AttemptID)
		meta("Handed off", issue.LastHandoff.CreatedAt)
		if git := issue.LastHandoff.GitContext; git != nil {
			meta("Checkout", fmt.Sprintf("%s · %s @ %s · dirty=%t", git.Worktree, git.Branch, git.Head, git.Dirty))
		}
		add(lipgloss.Style{}, emptyText(issue.LastHandoff.Body))
	} else if entry == nil && m.data.detail(detailKey{m.selectedIssueID, depsTab, m.viewer}) == nil && m.detailError == "" {
		add(m.styles.muted, "Loading issue details…")
	} else {
		add(m.styles.muted, "—")
	}
	return lines, offset
}

func emptyText(text string) string {
	if text == "" {
		return "—"
	}
	return text
}
