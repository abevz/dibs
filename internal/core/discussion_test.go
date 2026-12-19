package core

import (
	"slices"
	"strings"
	"testing"
)

func TestNormalizeCreateDiscussion(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*CreateDiscussionRequest)
	}{
		{"duplicate", func(r *CreateDiscussionRequest) { r.Participants = []string{"agent", " AGENT "} }},
		{"reserved", func(r *CreateDiscussionRequest) { r.Participants[0] = " OWNER " }},
		{"bad slug", func(r *CreateDiscussionRequest) { r.Participants[0] = "bad slug" }},
		{"too few", func(r *CreateDiscussionRequest) { r.Participants = r.Participants[:1] }},
		{"too many", func(r *CreateDiscussionRequest) { r.Participants = make([]string, 9) }},
		{"bad moderator", func(r *CreateDiscussionRequest) { r.Moderator = "bad moderator" }},
		{"extra round", func(r *CreateDiscussionRequest) { r.MaxRounds = 4 }},
		{"cap too low", func(r *CreateDiscussionRequest) { r.MaxNoteBytes = 255 }},
		{"cap too high", func(r *CreateDiscussionRequest) { r.MaxNoteBytes = 32769 }},
		{"blank brief", func(r *CreateDiscussionRequest) { r.Brief = " \t\n\u00a0" }},
		{"brief too large", func(r *CreateDiscussionRequest) { r.Brief = strings.Repeat("я", 16385) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := CreateDiscussionRequest{Project: "demo", Title: "Title", Actor: "creator", Brief: "Brief", Participants: []string{" CLAUDE ", "Codex"}}
			got, err := NormalizeCreateDiscussion(req)
			if err != nil || got.Moderator != "owner" || got.MaxRounds != 2 || got.MaxNoteBytes != 8192 || !slices.Equal(got.Participants, []string{"claude", "codex"}) {
				t.Fatalf("defaults: %+v, %v", got, err)
			}
			tc.change(&req)
			if _, err := NormalizeCreateDiscussion(req); err == nil {
				t.Fatal("expected validation failure")
			}
		})
	}
}

func TestDiscussionTokenEstimate(t *testing.T) {
	for _, tc := range []struct {
		text string
		want int
	}{{"", 0}, {"a", 1}, {"abcd", 1}, {"яaя", 2}} {
		if got := EstimateTokens(tc.text); got != tc.want {
			t.Errorf("EstimateTokens(%q) = %d, want %d", tc.text, got, tc.want)
		}
	}
	for cap, want := range map[int]int{256: 16384, 8192: 16384, 8193: 16386, 32768: 65536} {
		if got := DiscussionSynthesisMaxBytes(cap); got != want {
			t.Errorf("DiscussionSynthesisMaxBytes(%d) = %d, want %d", cap, got, want)
		}
	}
}
