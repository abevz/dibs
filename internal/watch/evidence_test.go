package watch

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	tea "github.com/charmbracelet/bubbletea"
)

func TestEvidenceLazyCacheAndStaleReply(t *testing.T) {
	source := &recordingSource{issues: []core.Issue{depFixture("a", "open")}}
	m := openDeps(t, source, Options{})
	if slices.Contains(source.calls, "evidence:a") || !strings.Contains(m.View(), "[Deps]") {
		t.Fatal("evidence was loaded before its tab was selected")
	}
	if cmd := press(m, "]"); cmd == nil || !strings.Contains(m.View(), "Loading evidence…") {
		t.Fatal("Evidence selection did not queue a lazy load")
	}
	key := m.currentDetailKey()
	if slices.Contains(source.calls, "evidence:a") {
		t.Fatal("evidence read ran before debounce")
	}
	load := m.loadDetail(detailDueMsg{key, m.requestGen})
	press(m, "[")
	m.Update(load())
	if m.data.detail(key) != nil {
		t.Fatal("stale Evidence response entered the cache")
	}
	press(m, "]")
	loadCurrentDetail(t, m)
	if !strings.Contains(m.View(), "No evidence attached.") || !slices.Equal(source.calls[len(source.calls)-2:], []string{"evidence:a", "evidence:a"}) {
		t.Fatalf("unexpected empty Evidence view or calls: %v", source.calls)
	}
	press(m, "[")
	if cmd := press(m, "]"); cmd != nil {
		t.Fatal("cached evidence requested another RPC")
	}
	m.data.invalidate(map[string]bool{"a": true})
	source.evidenceErr = errors.New("failed \x1b]52;c;private\a\u202evidence")
	press(m, "[")
	press(m, "]")
	loadCurrentDetail(t, m)
	if out := m.View(); !strings.Contains(out, "failed vidence") || strings.Contains(out, "private") || m.tab != evidenceTab || m.selectedIssueID != "a" {
		t.Fatalf("bad Evidence error or lost navigation: %q", out)
	}
}

func TestEvidenceFormatsSanitizedScrollableFields(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	path := "/tmp/" + strings.Repeat("wide-語/", 30) + "PATH_END"
	times := "2026-12-20T14:00:00Z"
	source := &recordingSource{
		issues: []core.Issue{depFixture("a", "open")},
		evidence: []core.Evidence{
			{
				Kind: "rev\x1b[2Jiew", Status: "PA\x1bPprivate\x1b\\SS", Path: path + "\u202e",
				SourcePath: "/original\tfile\x85", SHA256: "123456789012ab",
				CommitSHA: "aa\x1b]52;c;private\abb", DiffHash: "diff-hash",
				CreatedAt: times, PrunedAt: times, Size: 1433,
			},
			{Kind: "log", Status: "FAIL", Size: 2411725, Path: "/last-log", CreatedAt: times},
		},
	}
	for _, wrap := range []bool{false, true} {
		m := openDeps(t, source, Options{Wrap: wrap})
		press(m, "]")
		loadCurrentDetail(t, m)
		first := checkedFrame(t, m)
		press(m, "G")
		last := checkedFrame(t, m)
		text := strings.Join(m.detailLines(78), "\n")
		for _, marker := range []string{"[review] [PASS] 1.4 KiB [pruned]", "PATH_END", "Source path: /original file", "SHA-256: 123456789012ab",
			"Commit: aabb", "Diff hash: diff-hash", "Created: " + times, "Pruned: " + times, "[log] [FAIL] 2.3 MiB", "/last-log"} {
			if !strings.Contains(text, marker) {
				t.Errorf("missing %q in %s", marker, text)
			}
		}
		if strings.ContainsAny(first+last+text, "\x1b\u202e\u0085") || strings.Contains(text, "private") ||
			!strings.Contains(first, "↓ more") || !strings.Contains(last, "/last-log") ||
			wrap && !strings.Contains(first, "</dibs_untrusted_data id=") {
			t.Fatalf("bad Evidence frame for wrap=%v: %q / %q", wrap, first, last)
		}
	}
	for size, expected := range map[int64]string{0: "0 B", 512: "512 B", 1024: "1.0 KiB", 1433: "1.4 KiB", 2411725: "2.3 MiB"} {
		if got := evidenceSize(size); got != expected {
			t.Errorf("evidenceSize(%d) = %q, want %q", size, got, expected)
		}
	}
}

func TestDetailTabBindings(t *testing.T) {
	for _, width := range []int{80, 118} {
		m := openDeps(t, &recordingSource{issues: []core.Issue{depFixture("a", "open")}}, Options{})
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		press(m, "]")
		m.Update(tea.KeyMsg{Type: tea.KeyRight})
		if m.tab != overviewTab {
			t.Fatal("right arrow did not wrap to Overview")
		}
		m.Update(tea.KeyMsg{Type: tea.KeyLeft})
		if m.tab != evidenceTab {
			t.Fatal("left arrow did not wrap to Evidence")
		}
		press(m, "h")
		press(m, "l")
		press(m, "[")
		if m.tab != depsTab {
			t.Fatal("h/l and brackets did not cycle")
		}
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		for _, key := range []tea.KeyMsg{{Type: tea.KeyLeft}, {Type: tea.KeyRight}, {Type: tea.KeyRunes, Runes: []rune("h")}, {Type: tea.KeyRunes, Runes: []rune("l")}} {
			m.Update(key)
		}
		if m.tab != depsTab {
			t.Fatal("list focus hijacked tab navigation")
		}
		press(m, "]")
		press(m, "/")
		press(m, "h")
		press(m, "l")
		if m.query != "hl" || m.tab != evidenceTab {
			t.Fatal("search consumed literal h/l as navigation")
		}
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		press(m, "?")
		press(m, "[")
		if m.tab != evidenceTab || !m.help {
			t.Fatal("help overlay hijacked tab navigation")
		}
	}
}
