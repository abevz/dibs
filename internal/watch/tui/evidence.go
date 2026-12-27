package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/abevz/dibs/internal/core"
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

// Keep the original file identity separate from sanitized display fields.
// An escape sequence removed for display must never change which file we open.
type evidenceTarget struct {
	id, path, kind string
	linked, pruned bool
}

type evidenceItem struct {
	target         evidenceTarget
	header, status string
	fields         [][2]string
}

func loadEvidence(ctx context.Context, source InteractiveSource, issueID string) ([]evidenceItem, string, error) {
	attached, err := source.ListEvidence(ctx, issueID)
	items := make([]evidenceItem, 0, len(attached))
	if err != nil {
		err = fmt.Errorf("Evidence unavailable: %w", err)
	} else {
		for _, item := range attached {
			items = append(items, attachedEvidence(item))
		}
	}
	links, linkErr := loadLinkedArtifacts(ctx, source, issueID)
	items = append(items, links...)
	if err = errors.Join(err, linkErr); err != nil {
		if len(items) == 0 {
			return nil, "", err
		}
		return items, singleLine(err.Error()), nil
	}
	return items, "", nil
}

func loadLinkedArtifacts(ctx context.Context, source InteractiveSource, issueID string) ([]evidenceItem, error) {
	links, err := source.ListIssueLinks(ctx, issueID)
	if err != nil {
		return nil, fmt.Errorf("Linked artifacts unavailable: %w", err)
	}
	if len(links) == 0 {
		return nil, nil
	}

	// Links can cross repository boundaries. ArtifactRef has no title,
	// status or repository, so join by ID and retain only linked records.
	byID := make(map[string]core.Artifact, len(links))
	for _, ref := range links {
		byID[ref.ID] = core.Artifact{}
	}
	artifacts, err := source.ListArtifacts(ctx, "")
	if err != nil {
		err = fmt.Errorf("Artifact metadata unavailable: %w", err)
	}
	for _, artifact := range artifacts {
		if _, ok := byID[artifact.ID]; ok {
			byID[artifact.ID] = artifact
		}
	}
	items := make([]evidenceItem, 0, len(links))
	for _, ref := range links {
		a := byID[ref.ID]
		label := cmp.Or(a.Title, ref.RelativePath, ref.ID)
		item := evidenceItem{
			target: evidenceTarget{id: ref.ID, path: ref.RelativePath, kind: ref.Kind, linked: true},
			header: fmt.Sprintf("[%s] [%s] %s", singleLine(ref.Relation), singleLine(ref.Kind), singleLine(label)),
		}
		if a.Title != "" && ref.RelativePath != "" {
			item.fields = append(item.fields, [2]string{"Path", singleLine(ref.RelativePath)})
		}
		item.fields = append(item.fields, [2]string{"Status", singleLine(a.Status)}, [2]string{"Repo", singleLine(a.RepositoryID)})
		items = append(items, item)
	}
	return items, err
}

func attachedEvidence(raw core.Evidence) evidenceItem {
	item := sanitizeEvidence(raw)
	row := evidenceItem{
		target: evidenceTarget{id: raw.ID, path: raw.Path, kind: raw.Kind, pruned: raw.PrunedAt != ""},
		header: "[" + item.Kind + "]",
		status: strings.ToUpper(item.Status),
		fields: [][2]string{{"Path", item.Path}, {"Source path", item.SourcePath}, {"SHA-256", item.SHA256}},
	}
	if item.Status != "" {
		row.header += " [" + item.Status + "]"
	}
	row.header += " " + evidenceSize(item.Size)
	if row.target.pruned {
		row.header += " [pruned]"
	}
	if item.CommitSHA != "" {
		row.fields = append(row.fields, [2]string{"Commit", item.CommitSHA})
	}
	if item.DiffHash != "" {
		row.fields = append(row.fields, [2]string{"Diff hash", item.DiffHash})
	}
	row.fields = append(row.fields, [2]string{"Created", item.CreatedAt})
	if row.target.pruned {
		row.fields = append(row.fields, [2]string{"Pruned", item.PrunedAt})
	}
	return row
}

func (m *Model) evidenceSelection() ([]evidenceItem, int) {
	entry := m.data.detail(m.currentDetailKey())
	if entry == nil {
		return nil, 0
	}
	items := entry.Value.(detailData).evidence
	return items, clamp(m.evidenceCursor[m.selectedIssueID], len(items)-1)
}

func (m *Model) moveEvidence(key string, step int) {
	items, index := m.evidenceSelection()
	if len(items) == 0 {
		return
	}
	switch key {
	case "g":
		index = 0
	case "G":
		index = len(items) - 1
	default:
		index = clamp(index+step, len(items)-1)
	}
	m.evidenceCursor[m.selectedIssueID] = index
}

func (m *Model) selectedTarget() evidenceTarget {
	items, index := m.evidenceSelection()
	if len(items) == 0 {
		return evidenceTarget{}
	}
	return items[index].target
}
