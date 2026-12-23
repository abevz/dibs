package watch

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/abevz/dibs/internal/core"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const allProjectsLabel = "All projects"

type projectPicker struct {
	query  string
	cursor int
}

func (p *projectPicker) matches(projects []core.Project) []core.Project {
	query := strings.ToLower(p.query)
	matches := make([]core.Project, 0, len(projects)+1)
	if strings.Contains(strings.ToLower(allProjectsLabel), query) {
		matches = append(matches, core.Project{Key: allProjectsLabel})
	}
	for _, project := range projects {
		if strings.Contains(strings.ToLower(project.Key), query) ||
			strings.Contains(strings.ToLower(project.Name), query) {
			matches = append(matches, project)
		}
	}
	return matches
}

func (m *Model) openProjectPicker() {
	m.picker = &projectPicker{}
	if i := slices.IndexFunc(m.data.projects, m.matchesProject); i >= 0 {
		m.picker.cursor = i + 1 // All projects is the first row.
	}
}

func (p *projectPicker) reconcile(previous, current []core.Project) {
	before := p.matches(previous)
	after := p.matches(current)
	if len(before) > 0 {
		id := before[p.cursor].ID
		if i := slices.IndexFunc(after, func(project core.Project) bool { return project.ID == id }); i >= 0 {
			p.cursor = i
			return
		}
	}
	p.cursor = clamp(p.cursor, len(after)-1)
}

func (m *Model) projectPickerKey(msg tea.KeyMsg) tea.Cmd {
	p := m.picker
	switch msg.Type {
	case tea.KeyCtrlC:
		return tea.Quit
	case tea.KeyEsc:
		m.picker = nil
	case tea.KeyEnter:
		matches := p.matches(m.data.projects)
		if len(matches) > 0 {
			m.picker = nil
			return m.applyProject(matches[p.cursor])
		}
	case tea.KeyDown, tea.KeyCtrlN:
		p.cursor = clamp(p.cursor+1, len(p.matches(m.data.projects))-1)
	case tea.KeyUp, tea.KeyCtrlP:
		p.cursor = max(0, p.cursor-1)
	case tea.KeyBackspace, tea.KeyCtrlH:
		_, size := utf8.DecodeLastRuneInString(p.query)
		p.query = p.query[:len(p.query)-size]
		p.cursor = 0
	case tea.KeyRunes:
		p.query += singleLine(string(msg.Runes))
		p.cursor = 0
	case tea.KeySpace:
		p.query += " "
		p.cursor = 0
	}
	return nil
}

func (m *Model) applyProject(project core.Project) tea.Cmd {
	changed := m.project != project.ID && (project.ID == "" || !m.matchesProject(project))
	m.project = project.ID
	if changed {
		return tea.Batch(m.startIssueSearch(true), m.afterFilter())
	}
	return m.afterFilter()
}

func (m *Model) projectPickerView(height int) string {
	p := m.picker
	matches := p.matches(m.data.projects)
	width := min(m.width, 48)
	style := m.styles.focus
	if height >= 5 && width >= 12 {
		style = style.Border(lipgloss.RoundedBorder()).Width(width - 2)
		width -= 2
		height -= 2
	}
	var lines []string
	if height >= 2 {
		query := ansi.Truncate("Project: "+m.display(p.query), width-1, "…")
		lines = append(lines, m.styles.title.Render(query+"▏"))
		height--
	}
	hint := height >= 3 && width >= 31
	if hint {
		height--
	}
	if len(matches) == 0 {
		lines = append(lines, m.styles.muted.Render(ansi.Truncate("No matching projects.", width, "…")))
	} else {
		rows := min(10, height, len(matches))
		start := clamp(p.cursor-rows/2, len(matches)-rows)
		for i, project := range matches[start : start+rows] {
			label := m.display(project.Key)
			if project.Name != "" {
				label += "  " + m.display(project.Name)
			}
			marker, rowStyle := "  ", m.styles.muted
			if start+i == p.cursor {
				marker, rowStyle = "▸ ", m.styles.selected
			}
			lines = append(lines, rowStyle.Render(ansi.Truncate(marker+label, width, "")))
		}
	}
	if hint {
		lines = append(lines, m.styles.key.Render(ansi.Truncate("↑/↓ move · Enter select · Esc cancel", width, "…")))
	}
	return style.Render(strings.Join(lines, "\n"))
}
