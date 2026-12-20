package watch

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/abevz/dibs/internal/core"
)

// TimelineItem is one chronological row. Attempt links annotate lifecycle rows
// in place so grouping does not move notes out of chronological order.
type TimelineItem struct {
	At          string
	ID          string
	Sequence    int64
	Kind        string
	Actor       string
	Body        string
	Correction  string
	Attempt     string
	AttemptHead bool
	Heartbeats  int
}

type attemptPayload struct {
	ID         string `json:"attempt_id"`
	Generation int64  `json:"lease_generation"`
	Reason     string `json:"end_reason"`
	Heartbeats int    `json:"heartbeat_count"`
}

type timelineAttempt struct {
	label    string
	total    int
	beatRows int
	shown    bool
}

// BuildTimeline merges generic issue reads. Only explicit attempt identifiers
// correlate events. Discussion note events are anonymous, even if a future
// server were to supply more fields in the generic event stream.
func BuildTimeline(events []core.Event, notes []core.Note, issue core.Issue) []TimelineItem {
	events = slices.Clone(events)
	slices.SortFunc(events, func(a, b core.Event) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.Sequence, b.Sequence), cmp.Compare(a.ID, b.ID))
	})
	payloads := make([]attemptPayload, len(events))
	idsByGen := make(map[int64]string)
	gensByID := make(map[string]int64)
	conflictingGen := make(map[int64]bool)
	conflictingID := make(map[string]bool)
	for i, event := range events {
		if !attemptEvent(event.EventType) {
			continue
		}
		var payload attemptPayload
		if json.Unmarshal([]byte(event.PayloadJSON), &payload) != nil {
			continue
		}
		payloads[i] = payload
		if payload.ID == "" || payload.Generation <= 0 {
			continue
		}
		gen, id := payload.Generation, payload.ID
		if previous := idsByGen[gen]; previous != "" && previous != id {
			conflictingGen[gen] = true
		}
		if previous := gensByID[id]; previous != 0 && previous != gen {
			conflictingID[id] = true
		}
		idsByGen[gen], gensByID[id] = id, gen
	}
	groups := make(map[string]*timelineAttempt)
	eventGroups := make([]*timelineAttempt, len(events))
	var loneHeartbeats int
	var firstLoneHeartbeat int
	for i, event := range events {
		p := payloads[i]
		id, gen := p.ID, p.Generation
		if id == "" && gen > 0 {
			id = idsByGen[gen]
		}
		if gen <= 0 {
			gen = gensByID[id]
		}
		key := ""
		switch {
		case conflictingGen[gen] || conflictingID[id]:
		case id != "":
			key = "id:" + id
		case gen > 0:
			key = fmt.Sprintf("gen:%d", gen)
		}
		if key == "" {
			if heartbeatEvent(event.EventType) && !event.Superseded && len(event.SupersededBy) == 0 {
				if loneHeartbeats == 0 {
					firstLoneHeartbeat = i
				}
				loneHeartbeats++
			}
			continue
		}
		group := groups[key]
		if group == nil {
			label := "Attempt " + singleLine(id)
			if gen > 0 {
				label = fmt.Sprintf("Attempt #%d · gen=%d", gen, gen)
				if id != "" {
					label += " · " + singleLine(id)
				}
			}
			group = &timelineAttempt{label: label}
			groups[key] = group
		}
		eventGroups[i] = group
		group.total = max(group.total, p.Heartbeats)
		if heartbeatEvent(event.EventType) {
			group.beatRows++
		}
	}
	items := make([]TimelineItem, 0, len(events)+len(notes))
	for i, event := range events {
		item := TimelineItem{
			At: singleLine(event.CreatedAt), ID: event.ID, Sequence: event.Sequence,
			Kind: singleLine(event.EventType), Actor: singleLine(event.Actor),
			Correction: timelineCorrection(event.Superseded, event.SupersededBy),
		}
		if issue.IssueType == core.DiscussionIssueType && event.EventType == "discussion_note_added" {
			item.Actor, item.Correction = "", ""
			item.Body = "Discussion submission recorded"
		}
		group := eventGroups[i]
		if heartbeatEvent(event.EventType) && item.Correction == "" {
			if group == nil && i == firstLoneHeartbeat && loneHeartbeats > 0 {
				item.Actor, item.Heartbeats = "", loneHeartbeats
				items = append(items, item)
			}
			continue
		}
		if group != nil {
			item.Attempt = group.label
			item.AttemptHead = !group.shown
			if item.AttemptHead {
				item.Heartbeats = max(group.total, group.beatRows)
				group.shown = true
			}
		}
		if reason := payloads[i].Reason; reason != "" {
			item.Body = singleLine(reason)
		}
		items = append(items, item)
	}
	for i, group := range eventGroups {
		if group != nil && !group.shown {
			event := events[i]
			items = append(items, TimelineItem{
				At: singleLine(event.CreatedAt), ID: event.ID, Sequence: event.Sequence,
				Attempt: group.label, AttemptHead: true, Heartbeats: max(group.total, group.beatRows),
			})
			group.shown = true
		}
	}
	if issue.IssueType != core.DiscussionIssueType {
		for _, note := range notes {
			items = append(items, TimelineItem{
				At: singleLine(note.CreatedAt), ID: note.ID, Kind: "note",
				Actor: singleLine(note.Author), Body: multiline(note.Body),
				Correction: timelineCorrection(note.Superseded, note.SupersededBy),
			})
		}
	}
	slices.SortStableFunc(items, func(a, b TimelineItem) int {
		if a.At == b.At && (a.Kind == "note") != (b.Kind == "note") {
			if a.Kind == "note" {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(a.At, b.At), cmp.Compare(a.Sequence, b.Sequence), cmp.Compare(a.ID, b.ID))
	})
	return items
}

func attemptEvent(kind string) bool {
	switch kind {
	case "issue_claimed", "issue_released", "issue_operator_released", "issue_handed_off",
		"lease_expired", "issue_closed", "issue_operator_closed":
		return true
	default:
		return heartbeatEvent(kind)
	}
}

func heartbeatEvent(kind string) bool {
	return kind == "heartbeat" || kind == "lease_heartbeat" || kind == "issue_heartbeat"
}

func timelineCorrection(superseded bool, links []core.Correction) string {
	var result string
	if superseded || len(links) != 0 {
		result = "[corrected]"
	}
	for _, link := range links {
		result += "\nSuperseded by " + singleLine(link.EventID) + " · " + singleLine(link.Actor) + "\n" +
			multiline(link.Reason) + "\n" + multiline(link.Body)
	}
	return result
}
