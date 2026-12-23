package watch

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/abevz/dibs/internal/report"
	"github.com/abevz/dibs/internal/statsfmt"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type statsRow struct {
	text    string
	heading bool
	project string // Exact source key, never the truncated display label.
}

// Reserve space for the title and key bar in addition to the outer framing.
func (m *Model) statsBounds() (width, height int, border bool) {
	width, height = min(120, m.width), m.modalHeight(m.geometry())
	border = height >= 5 && width >= 12
	if border {
		width -= 2
		height -= 2
	}
	return width, max(0, height-2), border
}

func statsRate(c report.Coverage) string {
	return fmt.Sprintf("%d/%d (%.1f%%)", c.Numerator, c.Denominator, c.Ratio*100)
}

// Lay out the report only on a fresh result or resize, never on a clock tick.
func (m *Model) layoutStats() {
	stats := m.stats
	r := stats.result
	width, _, _ := m.statsBounds()
	width = max(1, width-2) // selection marker
	count := r.Inventory.ByStatus
	rows := []statsRow{
		{heading: true, text: fmt.Sprintf("Inventory now · Total %d · Ready %d", r.Inventory.Total, r.Inventory.Ready)},
		{text: fmt.Sprintf("Open %d · In progress %d · Blocked %d", count["open"], count["in_progress"], count["blocked"])},
		{text: fmt.Sprintf("Done %d · Cancelled %d · Deferred %d", count["done"], count["cancelled"], count["deferred"])},
	}
	if stats.project == "" && r.ByProject != nil {
		rows = append(rows, statsRow{heading: true, text: fmt.Sprintf("Projects: %d", len(r.ByProject))})
		if len(r.ByProject) > 0 {
			stats.tableHeader = len(rows)
			rows = append(rows, m.statsTable(r, width)...)
		}
	}
	heading := func(text string) { rows = append(rows, statsRow{text: text, heading: true}) }
	add := func(text string) {
		for _, line := range strings.Split(ansi.Wrap(text, width, ""), "\n") {
			rows = append(rows, statsRow{text: line})
		}
	}
	heading("Flow · " + statsPeriods[stats.period].label)
	if r.Window.Until != "" {
		window := r.Window.Until
		if r.Window.Since != "" {
			window = r.Window.Since + " to " + window
		}
		add("Window: " + m.display(singleLine(window)))
	}
	add(fmt.Sprintf("Created %d · Reopened %d", r.Flow.Created, r.Flow.Reopened))
	add(fmt.Sprintf("Closed %d (incl. cancelled %d)", r.Flow.Closed, r.Flow.Cancelled))
	add("Lead time: " + statsfmt.Percentiles(r.Flow.LeadTime))
	heading(fmt.Sprintf("Attempts · Claims %d · Completed %d", r.Attempts.Claims, r.Attempts.Completed))
	add("Duration: " + statsfmt.Percentiles(r.Attempts.Duration))
	add("Multi-attempt issues · " + statsRate(r.Attempts.Churn))
	outcomes := []string{"Outcomes:"}
	for _, key := range slices.Sorted(maps.Keys(r.Attempts.Outcomes)) {
		outcomes = append(outcomes, fmt.Sprintf("%s=%d", m.display(singleLine(key)), r.Attempts.Outcomes[key]))
	}
	add(strings.Join(outcomes, " "))
	heading("Quality")
	add("Handoffs among releases · " + statsRate(r.Handoff))
	add("Coverage · notes " + statsRate(r.Coverage.Notes) + " · spec links " + statsRate(r.Coverage.SpecLinks))
	add("           SCM metadata " + statsRate(r.Coverage.SCMCloseMetadata))
	quality := fmt.Sprintf("Data quality: %d legacy events in scope", r.DataQuality.LegacyEventCount)
	if r.DataQuality.LegacyEventsIncluded {
		quality += fmt.Sprintf(", exact ordering starts at sequence %d", r.DataQuality.ExactOrderingFromSequence)
	}
	add(quality)
	stats.rows = rows
	stats.cursor = clamp(stats.cursor, len(rows)-1)
}

func (m *Model) statsTable(r report.Report, width int) []statsRow {
	// Reserve the full valid project key even when the right edge is clipped.
	const keyWidth = 16
	type cells [10]string
	keys := statsfmt.ProjectKeys(r.ByProject)
	data := make([]cells, len(keys))
	var widths [10]int
	for i, key := range keys {
		p := r.ByProject[key]
		data[i] = cells{
			strconv.Itoa(p.Total), strconv.Itoa(p.Open), strconv.Itoa(p.Ready), strconv.Itoa(p.InProgress),
			strconv.Itoa(p.Blocked), strconv.Itoa(p.Done), strconv.Itoa(p.Cancelled), strconv.Itoa(p.Deferred),
			fmt.Sprintf("%d/%d", p.Created7d, p.Closed7d), fmt.Sprintf("%.1f%%", statsfmt.Share(p.Total, r.Inventory.Total)),
		}
		for j, value := range data[i] {
			widths[j] = max(widths[j], len(value))
		}
	}
	header := cells{"TOTAL", "OPEN", "READY", "IN PROGRESS", "BLOCKED", "DONE", "CANCEL", "DEFER", "7D CREATE/CLOSE", "SHARE"}
	fullWidth := keyWidth
	for i, label := range header {
		fullWidth += max(widths[i], len(label)) + 1
	}
	if fullWidth > width {
		header = cells{"TOTAL", "OPEN", "READY", "WIP", "BLK", "DONE", "CAN", "DEF", "7D +/-", "SHARE"}
	}
	for i, label := range header {
		widths[i] = max(widths[i], len(label))
	}
	line := func(label string, values cells) string {
		label = ansi.Truncate(label, keyWidth, "…")
		var b strings.Builder
		b.WriteString(label)
		b.WriteString(strings.Repeat(" ", keyWidth-ansi.StringWidth(label)))
		for i, value := range values {
			fmt.Fprintf(&b, " %*s", widths[i], value)
		}
		return b.String()
	}
	rows := []statsRow{{text: line("PROJECT", header), heading: true}}
	for i, key := range keys {
		rows = append(rows, statsRow{text: line(m.display(singleLine(key)), data[i]), project: key})
	}
	return rows
}

func (m *Model) projectStatsView() string {
	stats := m.stats
	width, height, border := m.statsBounds()
	style := m.styles.focus
	if border {
		style = style.Border(lipgloss.RoundedBorder()).Width(width)
	}
	project := stats.project
	if project == "" {
		project = allProjectsLabel
	}
	title := "Statistics · " + statsPeriods[stats.period].label + " · " + m.display(project)
	clip := func(text string) string { return ansi.Truncate(text, width, "…") }
	if height == 0 {
		return m.styles.title.Render(clip(title))
	}
	hint := "←/→ period · Esc/s close"
	var body []string
	switch {
	case stats.waiting:
		body = []string{clip("Waiting for project snapshot…")}
	case stats.cancel != nil:
		body = []string{clip("Loading statistics…")}
	case stats.err != "":
		body = []string{clip("Stats error: " + m.display(stats.err))}
		hint += " · r retry"
	default:
		rows := stats.rows
		if stats.result.Version != "" {
			title += " · " + m.display(singleLine(stats.result.Version))
		}
		start := clamp(stats.cursor-height/2, len(rows)-height)
		end := min(len(rows), start+height)
		if len(rows) > height {
			indicator := fmt.Sprintf("%d of %d", stats.cursor+1, len(rows))
			title += strings.Repeat(" ", max(1, width-ansi.StringWidth(title)-ansi.StringWidth(indicator))) + indicator
		}
		hint = "j/k move · PgUp/PgDn · g/G · " + hint
		if rows[stats.cursor].project != "" {
			hint += " · Enter jump"
		}
		for i := start; i < end; i++ {
			row := rows[i]
			if i == start && row.project != "" && i < stats.cursor && height >= 3 {
				row = rows[stats.tableHeader] // Pin column labels inside long tables.
			}
			marker := "  "
			rowStyle := m.styles.focus
			if row.heading {
				rowStyle = m.styles.title
			}
			if i == stats.cursor {
				marker, rowStyle = "▸ ", m.styles.selected
			}
			body = append(body, rowStyle.Render(clip(marker+row.text)))
		}
	}
	lines := []string{m.styles.title.Render(clip(title))}
	lines = append(lines, body...)
	lines = append(lines, m.styles.key.Render(clip(hint)))
	return style.Render(strings.Join(lines, "\n"))
}
