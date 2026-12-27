package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

func TestWaitingSlice(t *testing.T) {
	issue := depFixture("1", "open")
	issue.WaitingForOwner = true
	issue.LastHandoff = &core.Note{Reason: "need_owner", GitContext: &core.HandoffGitContext{Branch: "work\x1b[31m"}}
	source := &recordingSource{issues: []core.Issue{depFixture("2", "open"), issue}}
	m := testModel(t, source, Options{})
	installBoard(t, m)
	press(m, "6")
	if !slices.Equal(m.visibleIDs(), []string{"1"}) || !strings.Contains(m.View(), "WAITING FOR OWNER") || !strings.Contains(m.View(), "[OWNER]") {
		t.Fatal(m.View())
	}
	if m.data.byID["1"].LastHandoff.GitContext.Branch != "work" {
		t.Fatal("unsanitized branch")
	}
}
