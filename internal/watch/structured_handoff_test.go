package watch

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
)

func TestWaitingBoard(t *testing.T) {
	fixture := &sourceFixture{
		projects: []core.Project{{ID: "p", Key: "demo"}},
		issues: []core.Issue{
			{ID: "1", ShortID: "demo-1", ProjectID: "p", Status: "open", Title: "API key", WaitingForOwner: true, LastHandoff: &core.Note{Reason: "need_owner", Body: "HANDOFF: decide"}},
			{ID: "2", ShortID: "demo-2", ProjectID: "p", Status: "open", LastHandoff: &core.Note{Reason: "need_owner"}},
			{ID: "3", ShortID: "other-1", ProjectID: "other", Status: "open", WaitingForOwner: true},
		},
	}
	now := time.Now()
	snapshot, err := New(fixture, "demo").Refresh(t.Context(), now)
	if err != nil || len(snapshot.WaitingForOwner) != 1 || snapshot.WaitingForOwner[0].ID != "1" {
		t.Fatalf("waiting: %+v %v", snapshot.WaitingForOwner, err)
	}
	data, err := json.Marshal(snapshot)
	if err != nil || !strings.Contains(string(data), `"waiting_for_owner":[`) {
		t.Fatalf("snapshot: %s %v", data, err)
	}
	view := Render(snapshot, nil, now, 100, 30)
	if !strings.Contains(view, "WAITING FOR OWNER (1)") || !strings.Contains(view, "HANDOFF: decide") || !strings.Contains(view, "demo-1") {
		t.Fatal(view)
	}
}
