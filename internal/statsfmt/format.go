// Package statsfmt shares presentation conventions between dibs stats and watch.
package statsfmt

import (
	"fmt"
	"sort"

	"github.com/abevz/dibs/internal/report"
)

func ProjectKeys(projects map[string]report.ProjectStats) []string {
	keys := make([]string, 0, len(projects))
	for key := range projects {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := projects[keys[i]], projects[keys[j]]
		if a.Open != b.Open {
			return a.Open > b.Open
		}
		if a.Ready != b.Ready {
			return a.Ready > b.Ready
		}
		return keys[i] < keys[j]
	})
	return keys
}

// Share returns the project's percentage of current inventory.
func Share(count, total int) float64 {
	if total <= 0 {
		return 0
	}
	return float64(count) / float64(total) * 100
}

func Percentiles(values report.Percentiles) string {
	if values.SampleSize == 0 {
		return "no samples"
	}
	return fmt.Sprintf("n=%d p50=%s p75=%s p90=%s", values.SampleSize,
		Duration(values.P50Seconds), Duration(values.P75Seconds), Duration(values.P90Seconds))
}

func Duration(seconds float64) string {
	switch {
	case seconds < 60:
		return fmt.Sprintf("%.0fs", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%.0fm", seconds/60)
	case seconds < 86400:
		return fmt.Sprintf("%.1fh", seconds/3600)
	default:
		return fmt.Sprintf("%.1fd", seconds/86400)
	}
}
