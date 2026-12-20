package watch

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	tea "github.com/charmbracelet/bubbletea"
)

func depFixture(id, status string, links ...string) core.Issue {
	issue := core.Issue{ID: id, ShortID: "demo-" + id, Status: status}
	for i := 0; i < len(links); i += 2 {
		issue.Dependencies = append(issue.Dependencies, core.Dependency{
			IssueID: id, IssueShortID: issue.ShortID, DependsOnID: links[i+1],
			DependsOnShortID: "demo-" + links[i+1], Kind: links[i],
		})
	}
	return issue
}

func openDeps(t *testing.T, source *recordingSource, opts Options) *Model {
	t.Helper()
	m := testModel(t, source, opts)
	installBoard(t, m)
	press(m, "5")
	press(m, "enter")
	press(m, "]")
	press(m, "]")
	return m
}

func findDep(t *testing.T, m *Model, id string) depRow {
	t.Helper()
	for _, row := range m.dependencyTree(m.selectedIssueID).rows {
		if row.id == id {
			return row
		}
	}
	t.Fatalf("dependency %q missing", id)
	return depRow{}
}

func TestDependencyIndexDirectionsAndTerminalHistory(t *testing.T) {
	a := depFixture("a", "done", "blocks", "b", "blocks", "b", "parent", "c", "related", "d", "discovered-from", "e")
	a.Dependencies[0].IssueShortID += "\u202e"
	a.Dependencies[0].DependsOnShortID += "\x1b[2J"
	a.Dependencies[0].Kind += "\x1b[0m"
	source := &recordingSource{issues: []core.Issue{
		a, depFixture("b", "cancelled"), depFixture("c", "open"), depFixture("d", "open"), depFixture("e", "open"),
		depFixture("f", "in_progress", "blocks", "a", "parent", "a", "related", "a", "discovered-from", "a"),
	}}
	m := openDeps(t, source, Options{Wrap: true})
	links := m.data.byID["a"].Dependencies[0]
	if links.Kind != "blocks" || links.IssueID != "a" || links.DependsOnID != "b" || links.IssueShortID != "demo-a" || links.DependsOnShortID != "demo-b" {
		t.Fatalf("bad ingress dependency: %+v", links)
	}
	tree := m.dependencyTree("a")
	var result []string
	for _, row := range tree.rows {
		result = append(result, row.label+" "+row.status)
	}
	want := []string{"Blocked by ", "demo-b cancelled", "Blocks ", "demo-f in_progress", "Parent ", "demo-c open", "Children ", "demo-f in_progress", "Related → ", "demo-d open", "Related ← ", "demo-f in_progress", "Discovered from → ", "demo-e open", "Discovered from ← ", "demo-f in_progress"}
	if !slices.Equal(result, want) {
		t.Fatalf("unexpected sections: %v", result)
	}
	if tree := m.dependencyTree("f"); !slices.ContainsFunc(tree.rows, func(r depRow) bool { return r.id == "a" && r.status == "done" }) {
		t.Fatal("terminal issue missing from blocking relation")
	}
	if slices.ContainsFunc(source.calls, func(call string) bool { return strings.HasPrefix(call, "get:") }) {
		t.Fatalf("deps rendered with per-row reads: %v", source.calls)
	}
}

func TestDependencyTreeDiamondCyclesDepthAndCap(t *testing.T) {
	source := &recordingSource{issues: []core.Issue{
		depFixture("a", "open", "blocks", "c", "blocks", "b"),
		depFixture("b", "open", "blocks", "d", "blocks", "x", "blocks", "a"),
		depFixture("c", "open", "blocks", "d", "blocks", "c"),
		depFixture("d", "open", "blocks", "e"), depFixture("e", "open", "blocks", "f"),
		depFixture("f", "open"), depFixture("x", "open", "blocks", "a", "blocks", "b"),
	}}
	m := openDeps(t, source, Options{})
	for _, id := range []string{"b", "d", "x", "c"} {
		row := findDep(t, m, id)
		m.depCursor["a"] = row.key
		if cmd := press(m, " "); cmd != nil {
			t.Fatal("in-snapshot expansion requested an RPC")
		}
	}
	var diamonds, cycles []string
	for _, row := range m.dependencyTree("a").rows {
		switch row.marker {
		case "↑ see above":
			diamonds = append(diamonds, row.id)
		case "↻ cycle":
			cycles = append(cycles, row.id)
		}
		if row.id == "f" || row.id == "e" && row.expandable {
			t.Fatal("depth exceeded three edges")
		}
	}
	if !slices.Equal(diamonds, []string{"d"}) || !slices.Equal(cycles, []string{"a", "a", "b", "c"}) {
		t.Fatalf("diamonds=%v cycles=%v", diamonds, cycles)
	}
	out := strings.Join(m.detailLines(78), "\n")
	for _, marker := range []string{"├─", "└─", "│", "↻ cycle", "↑ see above"} {
		if !strings.Contains(out, marker) {
			t.Errorf("missing %q", marker)
		}
	}

	root := depFixture("root", "open")
	for i := range 70 {
		id := fmt.Sprint(i)
		root.Dependencies = append(root.Dependencies, core.Dependency{DependsOnID: id, Kind: "blocks", DependsOnShortID: "demo-" + id})
	}
	capped := openDeps(t, &recordingSource{issues: []core.Issue{root}}, Options{})
	tree := capped.dependencyTree("root")
	rows := slices.DeleteFunc(slices.Clone(tree.rows), func(row depRow) bool { return row.id == "" })
	if len(rows) != maxDepRows || !tree.truncated || !strings.Contains(strings.Join(capped.detailLines(78), "\n"), "truncated at 64-node limit") {
		t.Fatalf("bad cap: rows=%d truncated=%v", len(rows), tree.truncated)
	}
}

func TestDependencyFallbackAndNavigation(t *testing.T) {
	root := depFixture("a", "in_progress", "blocks", "z")
	for i := range 20 {
		id := fmt.Sprintf("%02d", i)
		root.Dependencies = append(root.Dependencies, core.Dependency{DependsOnID: id, Kind: "blocks", DependsOnShortID: "demo-" + id})
	}
	source := &recordingSource{
		issues:  []core.Issue{root},
		missing: map[string]core.Issue{"z": depFixture("z", "done", "blocks", "a")},
	}
	t.Setenv("NO_COLOR", "1")
	m := openDeps(t, source, Options{Wrap: true})
	source.calls = nil
	press(m, "G")
	row := findDep(t, m, "z")
	if !row.missing || !row.expandable {
		t.Fatalf("unloaded node unavailable: %+v", row)
	}
	first := press(m, " ")
	if first == nil || len(source.calls) != 0 {
		t.Fatal("missing node should be fetched only by the command")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.selectedIssueID != "z" || m.tab != depsTab || len(m.navStack) != 1 {
		t.Fatal("jump did not retain Deps or save the source")
	}
	entry := m.navStack[0]
	m.Update(first())
	if !slices.Equal(source.calls, []string{"get:z"}) || !strings.Contains(checkedFrame(t, m), "Stack: demo-a › demo-z") || !strings.Contains(m.View(), "[off-filter]") {
		t.Fatalf("jump read was not coalesced or lacked context: %v", source.calls)
	}
	press(m, "[")
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if m.selectedIssueID != entry.issueID || m.tab != entry.tab || m.scroll[m.currentScrollKey()] != entry.scroll || m.depCursor["a"] != entry.depCursor {
		t.Fatalf("Backspace failed to restore %+v", entry)
	}
	m.data.invalidate(map[string]bool{"z": true})
	press(m, " ") // Collapse the saved branch.
	cmd := press(m, " ")
	if cmd == nil {
		t.Fatal("expected a fresh fallback read after invalidation")
	}
	press(m, "]")
	m.Update(cmd())
	if _, present := m.depIssue("z"); present {
		t.Fatal("stale fallback reply was cached")
	}
	if strings.Contains(checkedFrame(t, m), "\x1b") {
		t.Fatal("framed tab contains terminal controls")
	}
}
