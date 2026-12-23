package watch

import (
	"context"
	"slices"
	"strings"

	"github.com/abevz/dibs/internal/report"
	tea "github.com/charmbracelet/bubbletea"
)

var statsPeriods = [...]struct{ label, since string }{
	{"7d", "168h"}, {"30d", "720h"}, {"All", ""},
}

type projectStatsModal struct {
	period      int
	project     string
	waiting     bool
	cancel      context.CancelFunc
	err         string
	result      report.Report
	rows        []statsRow
	cursor      int
	tableHeader int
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
	stats.rows, stats.cursor, stats.tableHeader = nil, 0, 0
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
	stats := m.stats
	stats.stopRequest()
	stats.err, stats.result = msg.err, msg.result
	if msg.err == "" {
		m.layoutStats()
		// Make the first project immediately actionable without hiding inventory.
		_, height, _ := m.statsBounds()
		if stats.tableHeader > 0 && stats.tableHeader+1 <= height/2 {
			stats.cursor = stats.tableHeader + 1
		}
	}
}

func (m *Model) projectStatsKey(key string) tea.Cmd {
	stats := m.stats
	switch key {
	case "esc", "s", "ctrl+c":
		stats.stopRequest()
		m.stats = nil
		if key == "ctrl+c" {
			return tea.Quit
		}
		return nil
	case "left":
		stats.period = (stats.period + len(statsPeriods) - 1) % len(statsPeriods)
		return m.requestProjectStats()
	case "right":
		stats.period = (stats.period + 1) % len(statsPeriods)
		return m.requestProjectStats()
	case "r":
		if stats.err != "" {
			return m.requestProjectStats()
		}
	case "enter":
		width, height, _ := m.statsBounds()
		if len(stats.rows) == 0 || width <= 2 || height == 0 {
			return nil
		}
		projectKey := stats.rows[stats.cursor].project
		if projectKey == "" {
			return nil
		}
		for _, project := range m.data.projects {
			if project.Key == projectKey {
				m.stats = nil
				return m.applyProject(project)
			}
		}
	case "j", "down":
		stats.cursor++
	case "k", "up":
		stats.cursor--
	case "g":
		stats.cursor = 0
	case "G":
		stats.cursor = len(stats.rows) - 1
	case "pgup", "pgdown", "ctrl+u", "ctrl+d":
		_, height, _ := m.statsBounds()
		step := max(1, height-2)
		if key == "pgup" || key == "ctrl+u" {
			step = -step
		}
		stats.cursor += step
	}
	stats.cursor = clamp(stats.cursor, len(stats.rows)-1)
	return nil
}
