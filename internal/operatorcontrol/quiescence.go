package operatorcontrol

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/abevz/dibs/internal/core"
)

const (
	BackgroundCommand = "background_command"
	Subagent          = "subagent"
	maxActiveWork     = 128
	overflowWorkID    = "activity-limit-reached"
)

type ActiveWork struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Detail    string `json:"detail,omitempty"`
	StartedAt string `json:"started_at"`
}

type SafePointStatus struct {
	Quiescent  bool         `json:"quiescent"`
	ActiveWork []ActiveWork `json:"active_work"`
}

var errActivityUnchanged = errors.New("activity unchanged")

func validWorkID(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= 128 && id != overflowWorkID &&
		strings.IndexFunc(id, unicode.IsControl) == -1
}

func (c Cache) StartWork(ctx context.Context, issueIDs []string, generation int64, work ActiveWork) error {
	if !validWorkID(work.ID) || (work.Kind != BackgroundCommand && work.Kind != Subagent) || len(work.Detail) > 256 {
		return fmt.Errorf("activity requires a valid ID, work kind, and detail of at most 256 bytes")
	}
	at := time.Now().UTC()
	if work.StartedAt != "" {
		var err error
		at, err = time.Parse(time.RFC3339, work.StartedAt)
		if err != nil {
			return fmt.Errorf("activity start time must be RFC 3339")
		}
	}
	work.StartedAt = at.UTC().Format(time.RFC3339)
	var overflow bool
	err := c.updateWork(ctx, issueIDs, generation, func(current []ActiveWork) []ActiveWork {
		for i, existing := range current {
			if existing.ID == work.ID {
				work.StartedAt = existing.StartedAt
				current[i] = work
				return current
			}
		}
		if len(current) >= maxActiveWork {
			overflow = true
			if slices.ContainsFunc(current, func(w ActiveWork) bool { return w.ID == overflowWorkID }) {
				return current
			}
			// A lost record must not let an attempt appear quiescent.
			return append(current, ActiveWork{ID: overflowWorkID, Kind: work.Kind, StartedAt: work.StartedAt})
		}
		return append(current, work)
	})
	if err == nil && overflow {
		return fmt.Errorf("activity limit reached; verify all work has stopped before using dibs hooks activity clear")
	}
	return err
}

func (c Cache) StopWork(ctx context.Context, issueIDs []string, generation int64, id string) error {
	if !validWorkID(id) {
		return fmt.Errorf("valid activity ID is required")
	}
	return c.updateWork(ctx, issueIDs, generation, func(current []ActiveWork) []ActiveWork {
		return slices.DeleteFunc(current, func(w ActiveWork) bool { return w.ID == id })
	})
}

func (c Cache) ReplaceWorkID(ctx context.Context, issueIDs []string, generation int64, oldID, newID string) error {
	if !validWorkID(oldID) || !validWorkID(newID) {
		return fmt.Errorf("valid activity IDs are required")
	}
	return c.updateWork(ctx, issueIDs, generation, func(current []ActiveWork) []ActiveWork {
		if oldID == newID {
			return current
		}
		if slices.ContainsFunc(current, func(w ActiveWork) bool { return w.ID == newID }) {
			return slices.DeleteFunc(current, func(w ActiveWork) bool { return w.ID == oldID })
		}
		for i := range current {
			if current[i].ID == oldID {
				current[i].ID = newID
				break
			}
		}
		return current
	})
}

func (c Cache) ClearWork(ctx context.Context, issueIDs []string, generation int64) error {
	return c.updateWork(ctx, issueIDs, generation, func([]ActiveWork) []ActiveWork { return nil })
}

func (c Cache) CheckSafePoint(ctx context.Context, issueIDs []string, generation int64) (quiescent bool, running []ActiveWork, err error) {
	err = c.access(ctx, false, func(s *state) error {
		quiescent, running = s.safePoint(issueIDs, generation)
		return nil
	})
	return quiescent, running, err
}

func FormatNotQuiescentError(running []ActiveWork) error {
	running = slices.Clone(running)
	sortWork(running)
	items := make([]string, 0, len(running))
	for _, work := range running {
		items = append(items, work.Kind+" "+strconv.Quote(work.ID))
	}
	return fmt.Errorf("cannot complete: %d active work item(s): %s; wait for them to finish or reconcile with dibs hooks activity stop/clear",
		len(items), strings.Join(items, ", "))
}

func (s *state) safePoint(issueIDs []string, generation int64) (bool, []ActiveWork) {
	running := s.runningWork(s.activityAliases(issueIDs, generation), generation)
	return len(running) == 0, running
}

func activityKey(issueID string, generation int64) string {
	return attemptKey(core.ControlStatusRequest{IssueID: issueID, LeaseGeneration: generation})
}

func (s *state) activityAliases(issueIDs []string, generation int64) []string {
	var aliases []string
	for _, id := range issueIDs {
		if id != "" && !slices.Contains(aliases, id) {
			aliases = append(aliases, id)
		}
	}
	for i := 0; i < len(aliases); i++ {
		for _, alias := range s.Attempts[activityKey(aliases[i], generation)].Aliases {
			if alias != "" && !slices.Contains(aliases, alias) {
				aliases = append(aliases, alias)
			}
		}
	}
	slices.Sort(aliases)
	return aliases
}

func (s *state) runningWork(aliases []string, generation int64) []ActiveWork {
	running := []ActiveWork{}
	seen := map[string]bool{}
	for _, id := range aliases {
		for _, work := range s.Attempts[activityKey(id, generation)].ActiveWork {
			if !seen[work.ID] {
				seen[work.ID] = true
				running = append(running, work)
			}
		}
	}
	sortWork(running)
	return running
}

func sortWork(work []ActiveWork) {
	slices.SortFunc(work, func(a, b ActiveWork) int {
		return strings.Compare(a.Kind+"\x00"+a.ID, b.Kind+"\x00"+b.ID)
	})
}

func (c Cache) updateWork(ctx context.Context, issueIDs []string, generation int64, edit func([]ActiveWork) []ActiveWork) error {
	if generation <= 0 {
		return fmt.Errorf("activity requires a positive lease generation")
	}
	err := c.access(ctx, true, func(s *state) error {
		aliases := s.activityAliases(issueIDs, generation)
		if len(aliases) == 0 {
			return fmt.Errorf("activity requires an issue ID")
		}
		previous := s.runningWork(aliases, generation)
		next := edit(slices.Clone(previous))
		sortWork(next)
		if slices.Equal(previous, next) && (len(next) == 0 ||
			slices.Equal(s.Attempts[activityKey(aliases[0], generation)].Aliases, aliases)) {
			return errActivityUnchanged
		}
		for i, id := range aliases {
			key := activityKey(id, generation)
			entry := s.Attempts[key]
			entry.Aliases, entry.ActiveWork = aliases, nil
			if i == 0 {
				entry.ActiveWork = next
			}
			s.Attempts[key] = entry
		}
		return nil
	})
	if errors.Is(err, errActivityUnchanged) {
		return nil
	}
	return err
}
