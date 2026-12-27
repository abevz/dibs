package store

import (
	"context"
	"time"

	"github.com/abevz/dibs/internal/core"
)

type ProjectStore interface {
	ProjectCreator
	ProjectLister
	ProjectSummaryLister
	ProjectResolver
}

type ProjectCreator interface {
	CreateProject(ctx context.Context, key, name, description string) (core.Project, error)
}

type ProjectLister interface {
	ListProjects(context.Context) ([]core.Project, error)
}

type ProjectSummaryLister interface {
	ListProjectSummaries(ctx context.Context, now time.Time) ([]core.ProjectSummary, error)
}

type ProjectResolver interface {
	GetProjectByKey(ctx context.Context, key string) (core.Project, error)
}

type RepoStore interface {
	RepoCreator
	RepoLister
	RepoRelocator
	ScopedRepoResolver
}

type ScopedRepoResolver interface {
	RepoResolver
	GetRepoInProject(ctx context.Context, projectID, idOrName string) (core.Repository, error)
}

type RepoCreator interface {
	CreateRepo(ctx context.Context, projectKey string, req core.CreateRepoRequest) (core.Repository, []core.RepoRemote, error)
}

type RepoLister interface {
	ListRepos(ctx context.Context, projectID string) ([]core.Repository, error)
	ListReposByProjectKey(ctx context.Context, projectKey string) ([]core.Repository, error)
}

type RepoResolver interface {
	GetRepo(ctx context.Context, idOrName string) (core.Repository, error)
}

type RepoRelocator interface {
	WorktreeLister
	RelocateRepo(ctx context.Context, repoID, expectedPath string, req core.RelocateRepoRequest, changes []core.WorktreePathChange) (core.RelocateRepoResult, error)
	ReplayRepoRelocate(ctx context.Context, repoID string, req core.RelocateRepoRequest) (core.RelocateRepoResult, bool, error)
}

type WorktreeStore interface {
	WorktreeRegistrar
	WorktreeLister
	WorktreeDeleter
}

type WorktreeRegistrar interface {
	RepoResolver
	UpsertWorktree(ctx context.Context, repoID string, req core.CreateWorktreeRequest) (core.Worktree, bool, error)
}

type WorktreeLister interface {
	RepoResolver
	ListWorktrees(ctx context.Context, repoID string) ([]core.Worktree, error)
}

type WorktreeDeleter interface {
	DeleteWorktree(ctx context.Context, id string) (core.Worktree, error)
}

type ArtifactStore interface {
	ArtifactRootCreator
	ArtifactRootLister
	ArtifactCreator
	ArtifactLister
}

type ArtifactRootCreator interface {
	RepoResolver
	CreateArtifactRoot(ctx context.Context, repoID string, req core.CreateArtifactRootRequest) (core.ArtifactRoot, error)
}

type ArtifactRootLister interface {
	RepoResolver
	ListArtifactRoots(ctx context.Context, repoID string) ([]core.ArtifactRoot, error)
}

type ArtifactCreator interface {
	RepoResolver
	CreateArtifact(ctx context.Context, repoID string, req core.CreateArtifactRequest) (core.Artifact, error)
}

type ArtifactLister interface {
	RepoResolver
	ListArtifacts(ctx context.Context, repoID string) ([]core.Artifact, error)
}

type EvidenceStore interface {
	EvidenceRegistrar
	EvidenceLister
	EvidencePruner
}

type EvidenceRegistrar interface {
	IssueResolver
	RegisterEvidence(context.Context, string, core.RegisterEvidenceRequest) (core.Evidence, error)
}

type EvidenceLister interface {
	IssueResolver
	ListEvidence(context.Context, string) ([]core.Evidence, error)
}

type EvidencePruner interface {
	IssueResolver
	PruneEvidence(context.Context, core.EvidenceMaintenanceRequest) ([]core.Evidence, error)
}
