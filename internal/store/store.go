// Package store defines the persistence boundary used by the API layer.
package store

import (
	"context"
	"io"
	"time"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/report"
)

// CoordinatorStore combines the contracts needed to wire the daemon.
// Handlers consume only their own subset of these operations.
type CoordinatorStore interface {
	HealthStore
	ExportStore
	StatsStore
	ProjectStore
	RepoStore
	WorktreeStore
	ArtifactStore
	EvidenceStore
	DiscussionStore
	ControlStore
	IssueReader
	IssueWriter
	LeaseStore
	IssueMetadataStore
	NoteStore
	CorrectionStore
	EventStore
}

type HealthStore interface {
	Ping(context.Context) error
}

type ExportStore interface {
	ExportJSONL(context.Context, io.Writer) error
}

type StatsStore interface {
	report.Source
}

// SafetyStore, LeaseExpirySweeper and OperationReaper are optional daemon
// capabilities. A store can provide any of them independently.
type SafetyStore interface {
	SafetySnapshot(context.Context, time.Time) (core.SafetySnapshot, error)
}

type LeaseExpirySweeper interface {
	RetireExpiredLeases(context.Context, time.Time) (int, error)
}

type OperationReaper interface {
	ReapOperations(context.Context, time.Time, int) (int, error)
}
