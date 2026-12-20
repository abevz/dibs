package watch

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/abevz/dibs/internal/core"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const maxDepDepth, maxDepRows = 3, 64

type depLink struct {
	id, shortID, kind string
}

type depIndex struct {
	out, in map[string][]depLink
}

func indexDeps(issues map[string]core.Issue) depIndex {
	index := depIndex{make(map[string][]depLink), make(map[string][]depLink)}
	for id, issue := range issues {
		for _, link := range outgoingDeps(issue) {
			index.out[id] = append(index.out[id], link)
			index.in[link.id] = append(index.in[link.id], depLink{id, issue.ShortID, link.kind})
		}
	}
	return index
}

func outgoingDeps(issue core.Issue) []depLink {
	var links []depLink
	type edge struct{ kind, id string }
	seen := make(map[edge]bool)
	for _, dependency := range issue.Dependencies {
		key := edge{dependency.Kind, dependency.DependsOnID}
		if key.id == "" || seen[key] {
			continue
		}
		seen[key] = true
		links = append(links, depLink{key.id, dependency.DependsOnShortID, key.kind})
	}
	return links
}

type depSection struct {
	label, kind string
	inbound     bool
	direction   string
}

var depSections = []depSection{
	{"Blocked by", "blocks", false, ""},
	{"Blocks", "blocks", true, ""},
	{"Parent", "parent", false, ""},
	{"Children", "parent", true, ""},
	{"Related", "related", false, " →"},
	{"Related", "related", true, " ←"},
	{"Discovered from", "discovered-from", false, " →"},
	{"Discovered from", "discovered-from", true, " ←"},
}

type depRow struct {
	key, id, label, status, prefix string
	expandable, expanded, missing  bool
	marker                         string
}

type depTree struct {
	rows      []depRow
	truncated bool
}

type navEntry struct {
	issueID   string
	tab       detailTab
	scroll    int
	depCursor string
}

func (m *Model) depIssue(id string) (core.Issue, bool) {
	if issue, ok := m.data.byID[id]; ok {
		return issue, true
	}
	if entry := m.data.detail(detailKey{id, depsTab, m.viewer}); entry != nil {
		return entry.Value.(detailData).issue, true
	}
	return core.Issue{}, false
}

func (m *Model) depLinks(id string, section depSection) []depLink {
	links := m.data.deps.out[id]
	if section.inbound {
		links = m.data.deps.in[id]
	} else if _, inSnapshot := m.data.byID[id]; !inSnapshot {
		if issue, found := m.depIssue(id); found {
			links = outgoingDeps(issue)
		}
	}
	var result []depLink
	for _, link := range links {
		if link.kind != section.kind {
			continue
		}
		if issue, found := m.depIssue(link.id); found {
			link.shortID = issue.ShortID
		}
		result = append(result, link)
	}
	slices.SortFunc(result, func(a, b depLink) int {
		return cmp.Or(cmp.Compare(a.shortID, b.shortID), cmp.Compare(a.id, b.id))
	})
	return result
}

func (m *Model) dependencyTree(root string) depTree {
	var tree depTree
	count := 0
	for i, section := range depSections {
		links := m.depLinks(root, section)
		if len(links) == 0 && i > 1 {
			continue
		}
		tree.rows = append(tree.rows, depRow{label: section.label + section.direction})
		if len(links) == 0 {
			tree.rows = append(tree.rows, depRow{label: "  —"})
			continue
		}
		ancestors := map[string]bool{root: true}
		seenOutsideAncestors := make(map[string]bool)
		var walk func([]depLink, string, string, int)
		walk = func(links []depLink, path, prefix string, depth int) {
			for i, link := range links {
				if count == maxDepRows {
					tree.truncated = true
					return
				}
				count++
				branch, below := "├─ ", "│  "
				if i == len(links)-1 {
					branch, below = "└─ ", "   "
				}
				row := depRow{key: path + strconv.Quote(link.id), id: link.id, label: link.shortID, prefix: prefix + branch}
				if row.label == "" {
					row.label = "(unknown reference)"
				}
				issue, known := m.depIssue(link.id)
				row.status, row.missing = issue.Status, !known
				var children []depLink
				switch {
				case ancestors[link.id]:
					row.marker = "↻ cycle"
				case seenOutsideAncestors[link.id]:
					row.marker = "↑ see above"
				case depth < maxDepDepth:
					children = m.depLinks(link.id, section)
					row.expandable = !known || len(children) > 0
					row.expanded = row.expandable && m.depExpanded[row.key]
				}
				tree.rows = append(tree.rows, row)
				seenOutsideAncestors[link.id] = true
				if row.expanded {
					ancestors[link.id] = true
					walk(children, row.key, prefix+below, depth+1)
					delete(ancestors, link.id)
					if tree.truncated {
						return
					}
				}
			}
		}
		walk(links, strconv.Quote(root)+strconv.Itoa(i)+":", "", 1)
		if tree.truncated {
			break
		}
	}
	return tree
}

type depPosition struct {
	row        depRow
	first, end int
}

func (m *Model) depLines(width int) ([]string, []depPosition) {
	var lines []string
	var positions []depPosition
	add := func(text string) {
		lines = append(lines, strings.Split(ansi.Hardwrap(text, width, true), "\n")...)
	}
	if issue, ok := m.depIssue(m.selectedIssueID); ok {
		add(m.styles.title.Render(m.display(issue.ShortID + "  " + issue.Title)))
	}
	if len(m.navStack) > 0 {
		var labels []string
		for _, entry := range m.navStack {
			if issue, ok := m.depIssue(entry.issueID); ok && issue.ShortID != "" {
				labels = append(labels, issue.ShortID)
			} else {
				labels = append(labels, "…")
			}
		}
		last := "(unloaded)"
		if issue, ok := m.depIssue(m.selectedIssueID); ok && issue.ShortID != "" {
			last = issue.ShortID
		}
		add(m.styles.muted.Render(m.display("Stack: " + strings.Join(append(labels, last), " › ") + "  [Enter jump · Backspace back]")))
	}
	if m.depError != "" {
		add(m.styles.warning.Render(m.display(m.depError)))
	}
	tree := m.dependencyTree(m.selectedIssueID)
	cursor := m.depCursor[m.selectedIssueID]
	if !slices.ContainsFunc(tree.rows, func(row depRow) bool { return row.id != "" && row.key == cursor }) {
		cursor = ""
	}
	for _, row := range tree.rows {
		if row.id == "" {
			add(m.styles.title.Render(row.label))
			continue
		}
		selected := row.key == cursor || cursor == "" && len(positions) == 0
		pointer, disclosure := "  ", "  "
		if selected {
			pointer = "▸ "
		}
		if row.expandable {
			disclosure = "▸ "
			if row.expanded {
				disclosure = "▾ "
			}
		}
		label := m.display(row.label)
		if selected {
			label = m.styles.selected.Render(label)
		}
		text := pointer + m.styles.muted.Render(row.prefix+disclosure) + label
		if row.missing {
			text += m.styles.muted.Render(" (unloaded)")
		} else if row.status != "" {
			style := m.styles.badge
			if terminalStatus(row.status) {
				style = m.styles.muted
			} else if row.status == "blocked" {
				style = m.styles.warning
			}
			text += " " + style.Render("["+m.display(row.status)+"]")
		}
		if row.marker == "↻ cycle" {
			text += " " + m.styles.warning.Render(row.marker)
		} else if row.marker != "" {
			text += " " + m.styles.muted.Render(row.marker)
		}
		first := len(lines)
		add(text)
		positions = append(positions, depPosition{row, first, len(lines)})
	}
	if tree.truncated {
		add(m.styles.warning.Render(fmt.Sprintf("… truncated at %d-node limit", maxDepRows)))
	}
	return lines, positions
}

func (m *Model) depPositions() ([]depPosition, int) {
	_, rows := m.depLines(max(4, m.geometry().detailWidth-2))
	cursor := m.depCursor[m.selectedIssueID]
	index := slices.IndexFunc(rows, func(row depPosition) bool { return row.row.key == cursor })
	return rows, max(0, index)
}

func (m *Model) depOffset(rows []depPosition, index, offset, height int) int {
	if len(rows) == 0 || height < 1 {
		return offset
	}
	row := rows[index]
	return min(row.first, max(offset, row.end-height))
}

func (m *Model) moveDependency(key string, step, height int) {
	rows, index := m.depPositions()
	if len(rows) == 0 {
		return
	}
	switch key {
	case "g":
		index = 0
	case "G":
		index = len(rows) - 1
	default:
		index = clamp(index+step, len(rows)-1)
	}
	scroll := m.currentScrollKey()
	m.depCursor[m.selectedIssueID] = rows[index].row.key
	m.scroll[scroll] = m.depOffset(rows, index, m.scroll[scroll], height)
	if key == "G" {
		m.scroll[scroll] = m.maxDetailOffset()
	}
}

func (m *Model) activateDependency(jump bool) tea.Cmd {
	rows, index := m.depPositions()
	if _, known := m.depIssue(m.selectedIssueID); !jump && !known && len(m.navStack) > 0 {
		m.depError = ""
		return m.loadMissingDependency(m.selectedIssueID)
	}
	if len(rows) == 0 {
		return nil
	}
	row := rows[index].row
	m.depCursor[m.selectedIssueID] = row.key
	m.depError = ""
	if jump {
		if row.id == m.selectedIssueID {
			return nil
		}
		m.navStack = append(m.navStack, navEntry{m.selectedIssueID, m.tab, m.scroll[m.currentScrollKey()], row.key})
		m.selectedIssueID = row.id
		cmd := m.syncDetail()
		if row.missing {
			return tea.Batch(cmd, m.loadMissingDependency(row.id))
		}
		return cmd
	}
	if row.expandable {
		m.depExpanded[row.key] = !row.expanded
		if row.missing && !row.expanded {
			return m.loadMissingDependency(row.id)
		}
		m.clampScroll()
	}
	return nil
}

func (m *Model) backDependency() tea.Cmd {
	last := len(m.navStack) - 1
	entry := m.navStack[last]
	m.navStack = m.navStack[:last]
	m.selectedIssueID, m.tab = entry.issueID, entry.tab
	m.depCursor[entry.issueID] = entry.depCursor
	m.scroll[m.currentScrollKey()] = entry.scroll
	return m.syncDetail()
}

type missingDepMsg struct {
	id     string
	viewer string
	issue  core.Issue
	err    string
}

func (m *Model) loadMissingDependency(id string) tea.Cmd {
	gen, pending := m.depPending[id]
	if pending && gen == 0 {
		return nil
	}
	m.depPending[id] = m.requestGen
	if pending {
		return nil
	}
	ctx, source, viewer := m.ctx, m.source, m.viewer
	return func() tea.Msg {
		issue, _, err := source.GetIssue(ctx, id)
		if err != nil {
			return missingDepMsg{id: id, viewer: viewer, err: singleLine(err.Error())}
		}
		return missingDepMsg{id: id, viewer: viewer, issue: sanitizeIssue(issue)}
	}
}

func (m *Model) acceptMissingDependency(msg missingDepMsg) {
	gen := m.depPending[msg.id]
	delete(m.depPending, msg.id)
	overview := m.tab == overviewTab && m.selectedIssueID == msg.id
	if msg.viewer != m.viewer || gen == 0 || gen != m.requestGen || (m.tab != depsTab && !overview) {
		return
	}
	if overview {
		m.detailError = msg.err
	} else {
		m.depError = msg.err
	}
	if msg.err == "" {
		m.data.putDetail(detailData{key: detailKey{msg.id, depsTab, m.viewer}, issue: msg.issue})
	} else {
		// Leave expandable references collapsed so Space retries a failed read.
		for _, row := range m.dependencyTree(m.selectedIssueID).rows {
			if row.id == msg.id {
				delete(m.depExpanded, row.key)
			}
		}
	}
	m.clampScroll()
}
