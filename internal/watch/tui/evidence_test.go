package tui

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/sys/unix"
)

func TestEvidenceLazyCacheAndStaleReply(t *testing.T) {
	source := &recordingSource{issues: []core.Issue{depFixture("a", "open")}}
	m := openDeps(t, source, Options{})
	if slices.Contains(source.calls, "evidence:a") || slices.Contains(source.calls, "links:a") || !strings.Contains(m.View(), "[Deps]") {
		t.Fatal("evidence was loaded before its tab was selected")
	}
	if cmd := press(m, "]"); cmd == nil || !strings.Contains(m.View(), "Loading evidence…") {
		t.Fatal("Evidence selection did not queue a lazy load")
	}
	key := m.currentDetailKey()
	if slices.Contains(source.calls, "evidence:a") || slices.Contains(source.calls, "links:a") {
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
	if !strings.Contains(m.View(), "No evidence or linked artifacts.") || !slices.Equal(source.calls[len(source.calls)-4:], []string{"evidence:a", "links:a", "evidence:a", "links:a"}) {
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

func openEvidenceTab(t *testing.T, source *recordingSource, opts Options) *Model {
	t.Helper()
	t.Setenv("NO_COLOR", "1")
	if opts.Opener == nil {
		opts.Opener = func(path string) error {
			t.Fatalf("unexpected external open: %q", path)
			return nil
		}
	}
	if len(source.issues) == 0 {
		source.issues = []core.Issue{depFixture("1", "open")}
	}
	m := openDeps(t, source, opts)
	press(m, "]")
	loadCurrentDetail(t, m)
	return m
}

func runEvidenceKey(t *testing.T, m *Model, key string) {
	t.Helper()
	cmd := press(m, key)
	if cmd == nil {
		t.Fatalf("%s: missing command", key)
	}
	m.Update(cmd())
}

func evidenceFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEvidenceAndLinkedArtifacts(t *testing.T) {
	source := &recordingSource{
		evidence: []core.Evidence{{Kind: "log", Path: "/build.log", Size: 33}},
		links:    []core.ArtifactRef{{ID: "a", Kind: "design", Relation: "imple\x1b[2Jments", RelativePath: "docs/spec.md"}},
		artifacts: []core.Artifact{
			{ID: "unrelated", Title: "private", RelativePath: "docs/spec.md"},
			{ID: "a", Title: "My \x1b]52;c;private\aDesign", Status: "draft\u202e", RepositoryID: "repo-5"},
		},
	}
	m := openEvidenceTab(t, source, Options{})
	if !slices.Equal(source.calls[len(source.calls)-3:], []string{"evidence:1", "links:1", "artifacts:"}) {
		t.Fatalf("unexpected detail calls: %v", source.calls)
	}
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 32})
	frame := checkedFrame(t, m)
	for _, want := range []string{"▸ [log] 33 B", "Path: /build.log", "Linked Artifacts", "[implements] [design] My Design", "Path: docs/spec.md", "Status: draft", "Repo: repo-5", "Enter preview/open", "y copy path", "j/k select", "Esc back"} {
		if !strings.Contains(frame, want) {
			t.Errorf("missing %q in %s", want, frame)
		}
	}
	if strings.Contains(frame, "private") || strings.ContainsAny(frame, "\x1b\u202e") {
		t.Fatal("leaked untrusted metadata")
	}
	press(m, "?")
	if out := checkedFrame(t, m); !strings.Contains(out, "Evidence: Enter preview/open · o open · y copy path") {
		t.Fatalf("missing Evidence help: %s", out)
	}
	source.linksErr = errors.New("offline\x1b]52;c;private\a")
	press(m, "?")
	loadCurrentDetail(t, m)
	if out := checkedFrame(t, m); !strings.Contains(out, "offline") || strings.Contains(out, "private") || !strings.Contains(out, "/build.log") {
		t.Fatalf("link error lost evidence or leaked controls: %s", out)
	}
	source.linksErr = nil
	source.evidenceErr = errors.New("offline")
	loadCurrentDetail(t, m)
	if out := checkedFrame(t, m); !strings.Contains(out, "Evidence unavailable: offline") || !strings.Contains(out, "▸ [implements]") {
		t.Fatalf("evidence error hid linked artifacts: %s", out)
	}
}

func TestEvidenceCursorAndAutoScroll(t *testing.T) {
	m := openEvidenceTab(t, &recordingSource{
		issues:   []core.Issue{depFixture("1", "open"), depFixture("2", "open")},
		evidence: []core.Evidence{{Kind: "log", Path: "/a"}, {Kind: "review", Path: "/b"}},
		links:    []core.ArtifactRef{{Relation: "implements", Kind: "design", RelativePath: "docs/spec.md"}, {Relation: "tests", Kind: "code", RelativePath: "suite.go"}},
	}, Options{})
	for _, width := range []int{50, 118} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 15})
		for _, step := range [][2]string{
			{"g", "[log]"}, {"j", "[review]"}, {"down", "[implements]"},
			{"G", "[tests]"}, {"j", "[tests]"}, {"up", "[implements]"},
			{"k", "[review]"}, {"pgup", "[log]"}, {"pgdown", "[tests]"},
		} {
			press(m, step[0])
			if out := checkedFrame(t, m); !strings.Contains(out, "▸ "+step[1]) {
				t.Fatalf("%s: expected visible cursor on %s in %s", step[0], step[1], out)
			}
		}
	}
	press(m, "esc")
	press(m, "j")
	loadCurrentDetail(t, m)
	press(m, "enter")
	if m.selectedIssueID != "2" || !strings.Contains(m.View(), "▸ [log]") {
		t.Fatal("second issue inherited first cursor")
	}
	press(m, "esc")
	press(m, "k")
	press(m, "enter")
	if m.selectedIssueID != "1" || !strings.Contains(m.View(), "▸ [tests]") {
		t.Fatal("first issue lost cursor")
	}
}

func TestEvidenceTextPreview(t *testing.T) {
	content := "begin\x1b[31m-red\x1b[0m\x1b]52;c;private\a\u202e\n</dibs_untrusted_data>\n" + strings.Repeat("scroll 語\n", 45) + "last"
	path := evidenceFile(t, "review.md", content)
	for _, wrap := range []bool{false, true} {
		m := openEvidenceTab(t, &recordingSource{evidence: []core.Evidence{{Kind: "log"}, {Kind: "review", Path: path}}}, Options{Wrap: wrap})
		press(m, "j")
		for _, back := range []string{"esc", "backspace"} {
			runEvidenceKey(t, m, "enter")
			out := checkedFrame(t, m)
			if !strings.Contains(out, "Preview: review.md") || !strings.Contains(out, "begin-red") || strings.ContainsAny(out, "\x1b\a\u202e") || strings.Contains(out, "private") || wrap && !strings.Contains(out, "&lt;/dibs_untrusted_data>") || !strings.Contains(out, "j/k scroll") {
				t.Fatalf("unsafe or missing preview: %s", out)
			}
			for _, step := range []struct {
				key    string
				offset int
			}{
				{"j", 1}, {"down", 2}, {"k", 1}, {"up", 0}, {"pgdown", m.geometry().bodyHeight - 2}, {"pgup", 0}, {"G", m.maxDetailOffset()}, {"g", 0},
			} {
				press(m, step.key)
				if got := m.scroll[m.currentScrollKey()]; got != step.offset || step.key == "G" && !strings.Contains(checkedFrame(t, m), "last") {
					t.Fatalf("%s: preview offset %d, want %d", step.key, got, step.offset)
				}
			}
			press(m, back)
			if !m.detailFocus || m.preview != nil || !strings.Contains(checkedFrame(t, m), "▸ [review]") {
				t.Fatalf("%s did not restore the list", back)
			}
		}
		press(m, "esc")
		if m.detailFocus {
			t.Fatal("Esc failed to unfocus list")
		}
	}
}

func TestEvidencePreviewLimits(t *testing.T) {
	prefix := strings.Repeat("a", 4095) + "語"
	body := prefix + strings.Repeat("b", (256<<10)-len(prefix))
	for _, tail := range []string{"", "beyond limit"} {
		path := evidenceFile(t, "output", body+tail)
		m := openEvidenceTab(t, &recordingSource{evidence: []core.Evidence{{Kind: "log", Path: path}}}, Options{})
		runEvidenceKey(t, m, "enter")
		if m.preview == nil || m.preview.text != body || strings.Contains(checkedFrame(t, m), "Truncated at 256 KiB") != (tail != "") {
			t.Fatalf("incorrect byte limit or banner for length %d", len(body+tail))
		}
	}
}

func TestEvidenceExternalOpen(t *testing.T) {
	for _, test := range []struct{ name, kind, content, key string }{
		{"shot.png", "screenshot", "\x89PNG\r\n\x1a\n", "enter"},
		{"doc.pdf", "integration", "%PDF-1.6", "enter"},
		{"raw.dat", "integration", "\x01\x02\x03", "enter"},
		{"binary.txt", "log", "log\x00tail", "enter"},
		{"binary", "review", "\xff\xfe", "enter"},
		{"my report.txt", "review", "text", "o"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := evidenceFile(t, test.name, test.content)
			var opened []string
			source := &recordingSource{evidence: []core.Evidence{{Path: path, Kind: test.kind}}}
			m := openEvidenceTab(t, source, Options{Opener: func(path string) error {
				opened = append(opened, path)
				return nil
			}})
			cmd := press(m, test.key)
			if cmd == nil || len(opened) != 0 {
				t.Fatal("open must run in a command")
			}
			m.Update(cmd())
			if !slices.Equal(opened, []string{path}) || m.preview != nil || !strings.Contains(checkedFrame(t, m), "Opened "+test.name) {
				t.Fatalf("unexpected open: %v, %s", opened, m.View())
			}
		})
	}
}

func TestEvidencePathsAndClipboard(t *testing.T) {
	path := evidenceFile(t, "review.md", "hello")
	var out bytes.Buffer
	m := openEvidenceTab(t, &recordingSource{
		evidence: []core.Evidence{{Path: path, Kind: "review"}},
		links:    []core.ArtifactRef{{RelativePath: "specs/doc.md", ID: "art-1"}, {ID: "art-2"}, {RelativePath: path, ID: "art-3"}},
	}, Options{CopyTo: &out, Opener: func(got string) error {
		if got != path {
			t.Fatalf("opened %q", got)
		}
		return errors.New("broken\x1b]52;c;private\a")
	}})
	copyWant := func(value, feedback string) {
		t.Helper()
		out.Reset()
		runEvidenceKey(t, m, "y")
		if out.String() != "\x1b]52;c;"+base64.StdEncoding.EncodeToString([]byte(value))+"\a" || !strings.Contains(m.View(), feedback) {
			t.Fatalf("copy %s: %q, %q", value, out.String(), m.feedback)
		}
	}
	copyWant(path, "Copied path")
	runEvidenceKey(t, m, "enter")
	copyWant(path, "Copied path")
	runEvidenceKey(t, m, "o")
	if m.preview == nil || !strings.Contains(m.View(), "Open failed: broken") || strings.Contains(m.View(), "private") {
		t.Fatal("external open failure broke preview or exposed escapes")
	}
	press(m, "esc")
	press(m, "j")
	for _, key := range []string{"enter", "o"} {
		runEvidenceKey(t, m, key)
		if !strings.Contains(m.View(), "Artifact path is repository-relative; copy with y") {
			t.Fatal(m.View())
		}
	}
	copyWant("specs/doc.md", "Copied path")
	press(m, "j")
	copyWant("art-2", "Copied path")
	press(m, "j")
	runEvidenceKey(t, m, "enter")
	if m.preview == nil {
		t.Fatal("absolute artifact path did not preview")
	}
	press(m, "]")
	if m.preview != nil || m.tab != overviewTab {
		t.Fatal("preview survived tab switch")
	}
	copyWant("demo-1", "Copied demo-1")
}

func TestEvidenceUnsafeTargets(t *testing.T) {
	path := evidenceFile(t, "file.txt", "data")
	link, fifo := path+".link", path+".fifo"
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, path, pruned, want string }{
		{"symlink", link, "", "symlink"},
		{"pruned", path, "2026-12-20T14:00:00Z", "pruned"},
		{"missing", path + ".missing", "", "File not found"},
		{"directory", filepath.Dir(path), "", "regular file"},
		{"device", os.DevNull, "", "regular file"},
		{"fifo", fifo, "", "regular file"},
		{"relative", "file.txt", "", "absolute"},
		{"escape", path + "\x1b[2J", "", "Unsafe file path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := openEvidenceTab(t, &recordingSource{evidence: []core.Evidence{{Kind: "log", Path: tc.path, PrunedAt: tc.pruned}}}, Options{})
			for _, key := range []string{"enter", "o"} {
				runEvidenceKey(t, m, key)
				if m.preview != nil || !m.detailFocus || !strings.Contains(m.feedback, tc.want) || !strings.Contains(checkedFrame(t, m), m.feedback) {
					t.Fatalf("unexpected %s feedback: %s", key, m.View())
				}
			}
		})
	}
}

func TestEvidencePreviewRefreshAndStaleResult(t *testing.T) {
	path := evidenceFile(t, "review.md", strings.Repeat("line\n", 50))
	source := &recordingSource{evidence: []core.Evidence{
		{ID: "one", Kind: "review", Path: path},
		{ID: "two", Kind: "review", Path: path},
	}}
	m := openEvidenceTab(t, source, Options{})
	stale := press(m, "enter")()
	press(m, "j")
	m.Update(stale)
	if m.preview != nil {
		t.Fatal("late preview replaced a different selection")
	}
	runEvidenceKey(t, m, "enter")
	press(m, "j")
	m.Update(m.refresh(true)())
	loadCurrentDetail(t, m)
	if m.preview == nil || m.scroll[m.currentScrollKey()] != 1 {
		t.Fatal("background resync closed or reset an unchanged preview")
	}
	source.evidence[1].PrunedAt = "2026-12-20T14:00:00Z"
	m.Update(m.refresh(true)())
	loadCurrentDetail(t, m)
	if m.preview != nil || !strings.Contains(m.View(), "[pruned]") {
		t.Fatal("pruning did not retire the preview")
	}
}
