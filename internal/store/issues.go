package store

import (
	"context"
	"time"

	"github.com/abevz/dibs/internal/core"
)

type IssueResolver interface {
	ResolveIssueID(ctx context.Context, idOrShortID string) (string, error)
}

type IssueBatchGetter interface {
	GetIssuesBatch(ctx context.Context, ids []string, includeNotes bool, noteLimit int) (core.IssueBatch, error)
}

type IssueReader interface {
	IssueBatchGetter
	IssueGetter
	IssueLister
	IssueSearcher
	ReadyIssueLister
}

type IssueGetter interface {
	IssueResolver
	GetIssue(ctx context.Context, id string) (core.Issue, *core.IssueLease, error)
}

type IssueLister interface {
	ListIssues(ctx context.Context, params core.IssueListParams) ([]core.Issue, error)
}

type IssueSearcher interface {
	SearchIssues(ctx context.Context, params core.IssueSearchParams) (core.IssueSearchPage, error)
}

type ReadyIssueLister interface {
	ProjectResolver
	ScopedRepoResolver
	ListReadyIssues(ctx context.Context, projectID, repoID string, tags []string) ([]core.Issue, error)
}

type IssueWriter interface {
	IssueCreator
	IssueUpdater
	IssueCloser
	OperatorIssueCloser
	OperatorIssueReopener
	OperatorIssueReleaser
	OperatorAttemptResetter
}

type IssueCreator interface {
	CreateIssue(ctx context.Context, projectKey string, req core.CreateIssueRequest) (core.Issue, error)
}

type IssueUpdater interface {
	IssueResolver
	UpdateIssue(ctx context.Context, issueID string, req core.UpdateIssueRequest) (core.Issue, error)
}

type IssueCloser interface {
	IssueResolver
	CloseIssue(ctx context.Context, issueID string, req core.CloseIssueRequest) (core.CloseIssueResult, error)
}

type OperatorIssueCloser interface {
	IssueResolver
	OperatorCloseIssue(ctx context.Context, issueID string, req core.OperatorCloseIssueRequest) (core.CloseIssueResult, error)
}

type OperatorIssueReopener interface {
	IssueResolver
	OperatorReopenIssue(ctx context.Context, issueID string, req core.OperatorReopenIssueRequest) (core.Issue, error)
}

type OperatorIssueReleaser interface {
	IssueResolver
	OperatorReleaseIssue(ctx context.Context, issueID string, req core.OperatorReleaseIssueRequest) (core.Issue, error)
}

type OperatorAttemptResetter interface {
	OperatorResetAttempts(ctx context.Context, issueID string, req core.OperatorResetAttemptsRequest) (core.Issue, error)
}

// LeaseStore retains the convenience methods used outside HTTP alongside
// the operation-aware entry points used by lease handlers.
type LeaseStore interface {
	IssueClaimer
	LeaseHeartbeatStore
	LeaseReleaser
	LeaseHandoffStore
	ClaimIssue(ctx context.Context, issueID, holder string, ttlSeconds int) (core.ClaimResponse, error)
	ClaimIssueWithSession(ctx context.Context, issueID, holder string, ttlSeconds int, sessionID string) (core.ClaimResponse, error)
	ClaimIssueWithMode(ctx context.Context, issueID, holder string, ttlSeconds int, sessionID, invocationMode string) (core.ClaimResponse, error)
	// HeartbeatLease renews the current unexpired lease. now is the daemon's UTC
	// wall-clock boundary; the renewal must affect exactly the lease identified
	// by issueID, leaseToken, and leaseGeneration or it fails with lease_expired.
	HeartbeatLease(ctx context.Context, issueID, leaseToken string, leaseGeneration int64, ttlSeconds int, now time.Time) (string, error)
	HeartbeatLeaseWithOperation(ctx context.Context, issueID string, req core.HeartbeatRequest, now time.Time) (string, error)
	// ReleaseLease atomically removes the current unexpired lease and records
	// the release transition/event. now is the daemon's UTC wall-clock boundary.
	ReleaseLease(ctx context.Context, issueID, leaseToken string, leaseGeneration int64, now time.Time) error
}

type IssueClaimer interface {
	IssueGetter
	// ClaimIssueWithOperation is the full claim entry point and the only one
	// that participates in the AFC-SDD-0159 idempotency ledger. The older
	// variants delegate to it with an empty OperationID.
	ClaimIssueWithOperation(ctx context.Context, issueID string, req core.ClaimRequest) (core.ClaimResponse, error)
}

type LeaseHeartbeatStore interface {
	IssueResolver
	HeartbeatLeaseStatus(context.Context, string, core.HeartbeatRequest, time.Time) (core.HeartbeatResponse, error)
}

type LeaseReleaser interface {
	IssueResolver
	ReleaseLeaseWithOperation(ctx context.Context, issueID string, req core.ReleaseRequest, now time.Time) error
}

type LeaseHandoffStore interface {
	IssueResolver
	HandoffLease(ctx context.Context, issueID string, req core.HandoffRequest) (core.HandoffResponse, error)
}
