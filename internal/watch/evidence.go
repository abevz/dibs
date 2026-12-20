package watch

import (
	"fmt"
	"strings"

	"github.com/abevz/dibs/internal/core"
	"github.com/charmbracelet/lipgloss"
)

func evidenceSize(bytes int64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	size := float64(bytes)
	for _, unit := range []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
		size /= 1024
		if size < 1024 {
			return fmt.Sprintf("%.1f %s", size, unit)
		}
	}
	return fmt.Sprintf("%d B", bytes)
}

func (m *Model) renderEvidence(items []core.Evidence, add func(lipgloss.Style, string), meta func(string, string)) {
	if len(items) == 0 {
		add(m.styles.muted, "No evidence attached.")
		return
	}
	for _, item := range items {
		header := "[" + item.Kind + "]"
		style := m.styles.badge
		if item.Status != "" {
			header += " [" + item.Status + "]"
			switch strings.ToUpper(item.Status) {
			case "PASS":
				style = m.styles.good
			case "FAIL":
				style = m.styles.warning
			}
		}
		header += " " + evidenceSize(item.Size)
		if item.PrunedAt != "" {
			header += " [pruned]"
		}
		add(style, header)
		meta("Path", item.Path)
		meta("Source path", item.SourcePath)
		meta("SHA-256", item.SHA256)
		if item.CommitSHA != "" {
			meta("Commit", item.CommitSHA)
		}
		if item.DiffHash != "" {
			meta("Diff hash", item.DiffHash)
		}
		meta("Created", item.CreatedAt)
		if item.PrunedAt != "" {
			meta("Pruned", item.PrunedAt)
		}
		add(m.styles.muted, "")
	}
}
