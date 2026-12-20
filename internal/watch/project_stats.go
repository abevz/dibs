package watch

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/abevz/dibs/internal/report"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var statsPeriods = [...]struct{ label, since string }{
	{"7d", "168h"}, {"30d", "720h"}, {"All", ""},
}

type projectStatsModal struct {
	period  int
	project string
	waiting bool
	cancel  context.CancelFunc
	err     string
	result  report.Report
}

type projectStatsMsg struct {
	gen    uint64
	err    string
	result report.Report
}

func (m *Model) openProjectStats() tea.Cmd {
	m.stats = &projectStatsModal{project: m.project}
	return m.requestProjectStats()
}

func (m *Model) requestProjectStats() tea.Cmd {
	stats := m.stats
	stats.stopRequest()
	stats.waiting, stats.err = false, ""
	if m.project != "" {
		index := slices.IndexFunc(m.data.projects, m.matchesProject)
		if index < 0 || m.data.projects[index].Key == "" {
			if !m.live.ready {
				stats.waiting = true
			} else {
				stats.err = "Project is missing from the board snapshot"
			}
			return nil
		}
		stats.project = m.data.projects[index].Key
	}
	query := report.Query{Project: stats.project, Since: statsPeriods[stats.period].since}
	ctx, cancel := context.WithCancel(m.ctx)
	stats.cancel = cancel
	m.statsGen++
	gen, source := m.statsGen, m.source
	return func() tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		result, err := source.GetStats(ctx, query)
		msg := projectStatsMsg{gen: gen, result: result}
		if err != nil {
			msg.err = strings.TrimSpace(singleLine(err.Error()))
			if msg.err == "" {
				msg.err = "Request failed"
			}
		}
		return msg
	}
}

func (stats *projectStatsModal) stopRequest() {
	if stats.cancel != nil {
		stats.cancel()
		stats.cancel = nil
	}
}

func (m *Model) acceptProjectStats(msg projectStatsMsg) {
	if m.stats == nil || m.stats.cancel == nil || msg.gen != m.statsGen {
		return
	}
	m.stats.stopRequest()
	m.stats.err, m.stats.result = msg.err, msg.result
}

func (m *Model) projectStatsKey(key string) tea.Cmd {
	switch key {
	case "esc", "s", "ctrl+c":
		m.stats.stopRequest()
		m.stats = nil
		if key == "ctrl+c" {
			return tea.Quit
		}
	case "left":
		m.stats.period = (m.stats.period + len(statsPeriods) - 1) % len(statsPeriods)
		return m.requestProjectStats()
	case "right":
		m.stats.period = (m.stats.period + 1) % len(statsPeriods)
		return m.requestProjectStats()
	case "r":
		if m.stats.err != "" {
			return m.requestProjectStats()
		}
	}
	return nil
}

func (m *Model) projectStatsView(height int) string {
	stats := m.stats
	width := min(64, m.width)
	style := m.styles.focus
	if height >= 5 && width >= 12 {
		width -= 2
		height -= 2
		style = style.Border(lipgloss.RoundedBorder()).Width(width)
	}
	project := stats.project
	if project == "" {
		project = allProjectsLabel
	}
	period := statsPeriods[stats.period].label
	title := "Statistics · " + period + " · " + m.display(project)
	hint := "←/→ period · Esc/s close"
	var rows []string
	switch {
	case stats.waiting:
		rows = []string{"Waiting for project snapshot…"}
	case stats.cancel != nil:
		rows = []string{"Loading statistics…"}
	case stats.err != "":
		rows = []string{"Stats error: " + m.display(stats.err)}
		hint += " · r retry"
	default:
		r := stats.result
		count := r.Inventory.ByStatus
		rows = []string{
			fmt.Sprintf("Inventory now · Total %d · Ready %d", r.Inventory.Total, r.Inventory.Ready),
			fmt.Sprintf("Open %d · In progress %d · Blocked %d", count["open"], count["in_progress"], count["blocked"]),
			fmt.Sprintf("Done %d · Cancelled %d · Deferred %d", count["done"], count["cancelled"], count["deferred"]),
			"Flow · " + period,
			fmt.Sprintf("Created %d · Reopened %d", r.Flow.Created, r.Flow.Reopened),
			fmt.Sprintf("Closed %d (incl. cancelled %d)", r.Flow.Closed, r.Flow.Cancelled),
			fmt.Sprintf("Attempts · Claims %d · Completed %d", r.Attempts.Claims, r.Attempts.Completed),
			fmt.Sprintf("Handoffs among releases · %d/%d", r.Handoff.Numerator, r.Handoff.Denominator),
		}
	}
	clip := func(text string) string { return ansi.Truncate(text, width, "…") }
	lines := []string{m.styles.title.Render(clip(title))}
	for _, row := range rows[:min(len(rows), max(0, height-2))] {
		lines = append(lines, clip(row))
	}
	if height > 1 {
		lines = append(lines, m.styles.key.Render(clip(hint)))
	}
	return style.Render(strings.Join(lines, "\n"))
}
