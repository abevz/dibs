package ghsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
)

func TestPublishWaitsBeforeListingComments(t *testing.T) {
	setupPublishTest(t)
	t.Setenv("XDG_STATE_HOME", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	lock, err := lockPublish(t.Context(), "issue")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	path := filepath.Join(home, ".local", "state", "dibs", "publish-locks", "issue.lock")
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("expected a private lock at %s: %v", path, err)
	}

	issue := core.Issue{ID: "issue", Status: "done", ExternalKey: "github:o/r#1"}
	c := &testCoordinator{events: []core.Event{{ID: "event", EventType: "issue_closed", PayloadJSON: `{"resolution":"done"}`}}}
	gh := &testGitHub{}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err = PublishIssue(ctx, c, gh, issue)
	if !errors.Is(err, context.DeadlineExceeded) || gh.listCalls != 0 || gh.createCalls != 0 {
		t.Fatalf("publish while locked: %v, calls=%+v", err, gh)
	}
	if _, err := PublishIssue(ctx, c, gh, issue); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("publish after cancellation: %v", err)
	}
}
