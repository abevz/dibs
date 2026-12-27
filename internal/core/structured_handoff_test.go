package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHandoffReasonsAndContext(t *testing.T) {
	for _, reason := range []string{"", "progress", "review", "need_owner", "blocked", "failed"} {
		t.Run(reason, func(t *testing.T) {
			want := reason
			if want == "" {
				want = "progress"
			}
			got, err := NormalizeHandoffReason(reason)
			if err != nil || got != want {
				t.Fatalf("reason %q: %v", got, err)
			}
			req := HandoffRequest{Reason: reason, Note: "next steps", GitContext: &HandoffGitContext{Worktree: "/checkout", Branch: "work", Head: "ab12345"}}
			if err := ValidateHandoffRequest(req); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(req)
			if err != nil || !strings.Contains(string(data), `"git_context":{"worktree":"/checkout","branch":"work","head":"ab12345","dirty":false}`) || strings.Contains(string(data), `"reason"`) != (reason != "") {
				t.Fatalf("request %s: %v", data, err)
			}
		})
	}
	if ValidateHandoffRequest(HandoffRequest{Reason: "other", Note: "next"}) == nil {
		t.Fatal("accepted unknown reason")
	}
}
