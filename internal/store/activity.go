package store

import (
	"context"

	"github.com/abevz/dibs/internal/core"
)

type IssueMetadataStore interface {
	DependencyAdder
	DependencyRemover
	TagAdder
	TagRemover
	ArtifactLinker
	ArtifactUnlinker
	IssueLinkLister
}

type DependencyAdder interface {
	IssueResolver
	AddDependency(ctx context.Context, issueID string, req core.AddDependencyRequest) error
}

type DependencyRemover interface {
	IssueResolver
	RemoveDependency(ctx context.Context, issueID, dependsOn, kind, actor string) error
}

type TagAdder interface {
	IssueResolver
	AddTag(ctx context.Context, issueID string, req core.AddTagRequest) error
}

type TagRemover interface {
	IssueResolver
	RemoveTag(ctx context.Context, issueID, tag, actor string) error
}

type ArtifactLinker interface {
	IssueResolver
	LinkArtifact(ctx context.Context, issueID string, req core.LinkArtifactRequest) (string, error)
}

type ArtifactUnlinker interface {
	IssueResolver
	UnlinkArtifact(ctx context.Context, issueID, artifact, relation, actor string) error
}

type IssueLinkLister interface {
	IssueResolver
	ListIssueArtifacts(ctx context.Context, issueID string) ([]core.ArtifactRef, error)
}

type NoteStore interface {
	NoteCreator
	NoteLister
}

type NoteCreator interface {
	IssueResolver
	CreateNote(ctx context.Context, issueID string, req core.CreateNoteRequest) (core.Note, error)
}

type NoteLister interface {
	IssueResolver
	ListNotes(ctx context.Context, issueID string) ([]core.Note, error)
}

type CorrectionStore interface {
	IssueResolver
	RecordCorrection(ctx context.Context, issueID string, req core.CreateCorrectionRequest) (core.Event, error)
}

type EventStore interface {
	IssueEventLister
	GlobalEventLister
	RecentEventLister
}

type IssueEventLister interface {
	IssueResolver
	ListEvents(ctx context.Context, issueID string) ([]core.Event, error)
}

type GlobalEventLister interface {
	ListGlobalEvents(ctx context.Context, since string, limit int) (core.EventPage, error)
}

type RecentEventLister interface {
	ListRecentEvents(ctx context.Context, limit int) (core.EventPage, error)
}

type DiscussionStore interface {
	CreateDiscussion(context.Context, core.CreateDiscussionRequest) (core.Discussion, error)
	GetDiscussion(context.Context, string, string, bool) (core.Discussion, error)
	ReadDiscussionRound(context.Context, string, string, string, bool) (core.DiscussionRound, error)
	PostDiscussionNote(context.Context, string, core.PostDiscussionNoteRequest) (core.DiscussionMutation, error)
	AdvanceDiscussionRound(context.Context, string, core.AdvanceDiscussionRoundRequest, bool) (core.DiscussionMutation, error)
	SynthesizeDiscussion(context.Context, string, core.SynthesizeDiscussionRequest, bool) (core.DiscussionMutation, error)
	CloseDiscussion(context.Context, string, core.CloseDiscussionRequest, bool) (core.DiscussionMutation, error)
}

type ControlStore interface {
	ChangeControl(context.Context, core.ControlChangeRequest) (core.ControlChange, error)
	ControlStatus(context.Context, core.ControlStatusRequest, bool) (core.ControlStatus, error)
	AcknowledgeControl(context.Context, core.ControlAckRequest) (core.ControlAck, error)
}
