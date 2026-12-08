package watch

import (
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
)

func TestWatchLabelsCorrectionsByTargetKind(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	snapshot := Snapshot{
		IssueNames: map[string]string{"issue": "demo-1"},
		Events: []core.Event{
			{IssueID: "issue", EventType: core.EventTypeCorrectionRecorded, CreatedAt: now.Format(time.RFC3339), PayloadJSON: `{"target_kind":"note","body":"private correction text"}`},
			{IssueID: "issue", EventType: core.EventTypeCorrectionRecorded, CreatedAt: now.Format(time.RFC3339), PayloadJSON: `{"target_kind":"event"}`},
		},
	}
	for _, view := range []string{Render(snapshot, nil, now, 100, 30), RenderOnce(snapshot, now)} {
		if !strings.Contains(view, "corrected note") || !strings.Contains(view, "corrected event") || strings.Contains(view, "private correction text") {
			t.Fatalf("unexpected correction labels in watch view:\n%s", view)
		}
	}
}
