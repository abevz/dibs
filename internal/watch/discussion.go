package watch

import (
	"fmt"
	"slices"
	"strings"

	"github.com/abevz/dibs/internal/core"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// ResolveViewer uses the identity provided for this read, then the operator's
// actor label, then the reserved non-participant viewer.
func ResolveViewer(explicit, envActor string) string {
	for _, raw := range []string{explicit, envActor} {
		if viewer := core.NormalizeDiscussionName(raw); viewer != "" {
			return viewer
		}
	}
	return core.DiscussionOwner
}

var tabLabels = [...]string{
	overviewTab: "Overview", historyTab: "History", depsTab: "Deps", evidenceTab: "Evidence",
	briefTab: "Brief", roundOneTab: "R1", roundTwoTab: "R2", roundThreeTab: "R3", synthesisTab: "Synthesis",
}

func discussionTab(tab detailTab) bool {
	return tab >= briefTab && tab <= synthesisTab
}

// The daemon returns all visible notes and the complete budget together. Use
// Brief as the canonical cache tab for this shared response, while checking
// async responses against the actual selected tab and viewer.
func cacheDetailKey(key detailKey) detailKey {
	if discussionTab(key.tab) {
		key.tab = briefTab
	}
	return key
}

func (m *Model) discussionDetail(id string) *core.Discussion {
	entry := m.data.detail(detailKey{id, briefTab, m.viewer})
	if entry == nil {
		return nil
	}
	return entry.Value.(detailData).discussion
}

func discussionRoundCount(d *core.Discussion) int {
	if d == nil || d.MaxRounds < 1 {
		return 2
	}
	return min(d.MaxRounds, 3)
}

func (m *Model) detailTabs() []detailTab {
	issue, _ := m.depIssue(m.selectedIssueID)
	if issue.IssueType != core.DiscussionIssueType {
		return []detailTab{overviewTab, historyTab, depsTab, evidenceTab}
	}
	tabs := []detailTab{briefTab, roundOneTab}
	rounds := discussionRoundCount(m.discussionDetail(issue.ID))
	if rounds >= 2 {
		tabs = append(tabs, roundTwoTab)
	}
	if rounds == 3 {
		tabs = append(tabs, roundThreeTab)
	}
	return append(tabs, synthesisTab, historyTab)
}

func (m *Model) normalizeTab() {
	tabs := m.detailTabs()
	if !slices.Contains(tabs, m.tab) {
		m.tab = tabs[0]
	}
}

func (m *Model) discussionBadge(id string) string {
	d := m.discussionDetail(id)
	if d == nil {
		return ""
	}
	switch {
	case terminalStatus(d.Issue.Status) || d.Phase == core.DiscussionClosed:
		return "closed"
	case d.Blind || !d.Revealed:
		return "blind R1"
	case d.Phase == core.DiscussionSynthesis:
		return "synthesis"
	case d.CurrentRound >= 1 && d.CurrentRound <= 3:
		return fmt.Sprintf("R%d", d.CurrentRound)
	default:
		return ""
	}
}

func (m *Model) renderDiscussion(d *core.Discussion, add func(lipgloss.Style, string), meta func(string, string), section func(string)) {
	blind := d.Blind || !d.Revealed
	viewer := singleLine(m.viewer)
	round := int(m.tab-roundOneTab) + 1
	switch m.tab {
	case briefTab:
		meta("Phase", d.Phase)
		meta("Round", fmt.Sprintf("%d/%d", d.CurrentRound, discussionRoundCount(d)))
		meta("Status", d.Issue.Status)
		meta("Viewer", viewer)
		if !blind {
			meta("Moderator", d.Moderator)
			meta("Participants", strings.Join(d.Participants, ", "))
		}
		section("Brief")
		add(lipgloss.Style{}, d.Issue.Description)
	case roundOneTab, roundTwoTab, roundThreeTab:
		if blind && round == 1 {
			add(m.styles.warning, fmt.Sprintf("Round 1 blind · Submitted %d/%d · Viewer: %s", d.SubmittedCount, d.TotalParticipants, viewer))
			status := "pending"
			if d.YourSubmitted {
				status = "submitted"
			}
			add(m.styles.muted, "Collecting Round 1 · Your status: "+status+" · Blind until reveal")
		} else if blind {
			add(m.styles.muted, "Waiting for Round 1 reveal.")
		} else if round > d.CurrentRound && d.Phase == core.DiscussionCollecting {
			add(m.styles.muted, fmt.Sprintf("Round %d has not opened yet.", round))
		} else if !m.renderDiscussionNotes(d.Notes, d.Budget, round, add, section) {
			add(m.styles.muted, fmt.Sprintf("No notes submitted for Round %d yet.", round))
		}
	case synthesisTab:
		if blind || !m.renderDiscussionNotes(d.Notes, d.Budget, 0, add, section) {
			add(m.styles.muted, "Synthesis not yet posted.")
		}
	}
	m.renderDiscussionBudget(d.Budget, blind, add, section)
}

func (m *Model) renderDiscussionNotes(notes []core.DiscussionNote, budget core.DiscussionBudget, round int, add func(lipgloss.Style, string), section func(string)) bool {
	found := false
	var participants []core.ParticipantBudget
	for _, item := range budget.Rounds {
		if item.Round == round {
			participants = item.ByParticipant
			break
		}
	}
	for _, note := range notes {
		if note.Round != round {
			continue
		}
		found = true
		section(note.Author)
		if round == 0 {
			add(m.styles.muted, fmt.Sprintf("%s · %d bytes · %d est. tokens", note.CreatedAt, budget.SynthesisBytes, budget.SynthesisEstTokens))
		} else if index := slices.IndexFunc(participants, func(p core.ParticipantBudget) bool { return p.Participant == note.Author }); index >= 0 {
			p := participants[index]
			add(m.styles.muted, fmt.Sprintf("%s · %d bytes · %d est. tokens", note.CreatedAt, p.Bytes, p.EstTokens))
		} else {
			add(m.styles.muted, note.CreatedAt)
		}
		add(lipgloss.Style{}, note.Body)
	}
	return found
}

func (m *Model) renderDiscussionBudget(b core.DiscussionBudget, blind bool, add func(lipgloss.Style, string), section func(string)) {
	section("Token Budget")
	row := func(label, notes, bytes, tokens string) {
		const labelWidth = 22
		width := ansi.StringWidth(m.display(label))
		if width > labelWidth {
			add(m.styles.muted, label)
			label, width = "", 0
		}
		add(m.styles.muted, fmt.Sprintf("%s%s %5s %12s %12s", label, strings.Repeat(" ", labelWidth-width), notes, bytes, tokens))
	}
	row("", "Notes", "UTF-8 bytes", "Est. tokens")
	row("Brief", "—", fmt.Sprint(b.BriefBytes), fmt.Sprint(b.BriefEstTokens))
	for _, round := range b.Rounds {
		if blind {
			if round.Round == 1 {
				row(fmt.Sprintf("R1: %d notes (blind)", round.NotesCount), fmt.Sprint(round.NotesCount), "—", "—")
			}
			continue
		}
		row(fmt.Sprintf("R%d", round.Round), fmt.Sprint(round.NotesCount), budgetNumber(round.TotalBytes), budgetNumber(round.EstTokens))
		for _, p := range round.ByParticipant {
			row("  "+p.Participant, "—", fmt.Sprint(p.Bytes), fmt.Sprint(p.EstTokens))
		}
	}
	if blind {
		return
	}
	row("Synthesis", "—", fmt.Sprint(b.SynthesisBytes), fmt.Sprint(b.SynthesisEstTokens))
	row("Total written", "—", fmt.Sprint(b.TotalWrittenBytes), fmt.Sprint(b.TotalWrittenEstTokens))
	row("Cumulative in/out", "—", "—", fmt.Sprintf("%d/%d", b.EstCumulativeInputTokens, b.EstCumulativeOutputTokens))
}

func budgetNumber(value *int) string {
	if value == nil {
		return "—"
	}
	return fmt.Sprint(*value)
}
