package ghsync

import (
	"encoding/json"
	"fmt"

	"github.com/abevz/dibs/internal/core"
)

type CloseRecord struct {
	Event         core.Event `json:"-"`
	PublicSummary string     `json:"public_summary"`
	Resolution    string     `json:"resolution"`
	Branch        string     `json:"branch"`
	PRURL         string     `json:"pr_url"`
	CommitSHA     string     `json:"commit_sha"`
}

func LatestClose(events []core.Event) (CloseRecord, error) {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].EventType == "issue_operator_closed" {
			return CloseRecord{}, fmt.Errorf("latest close was operator-close; GitHub publication supports issue close and issue run")
		}
		if events[i].EventType != "issue_closed" {
			continue
		}
		return parseClose(events[i])
	}
	return CloseRecord{}, fmt.Errorf("closed issue has no issue_closed event")
}

func parseClose(event core.Event) (CloseRecord, error) {
	var record CloseRecord
	if err := json.Unmarshal([]byte(event.PayloadJSON), &record); err != nil {
		return CloseRecord{}, fmt.Errorf("invalid close event: %w", err)
	}
	record.Event = event
	if record.Resolution != "done" && record.Resolution != "cancelled" {
		return CloseRecord{}, fmt.Errorf("close event has no valid resolution")
	}
	return record, nil
}

// ClosingNote is retained for the legacy CLI wrapper. Internal notes are
// never a source of public text, including for historical close events.
func ClosingNote([]core.Event, []core.Note, core.Event) string { return "" }
