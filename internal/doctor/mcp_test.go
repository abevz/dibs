package doctor

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

type mcpProbeExec struct {
	mockExec
	calls [][]string
}

func (e *mcpProbeExec) Command(name string, args ...string) ([]byte, error) {
	e.calls = append(e.calls, append([]string{name}, args...))
	return e.cmdOut, e.cmdErr
}

func TestEvaluateMCPBinary(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "path", "dibs-mcp")
	for _, tc := range []struct {
		name, output, cliVersion, cliRevision, status, message string
		health                                                 *core.Health
		probeErr                                               error
		missing                                                bool
	}{
		{name: "missing", missing: true, status: "WARN", message: "not found alongside dibs or in PATH"},
		{name: "old binary", probeErr: errors.New("unknown flag"), status: "WARN", message: "did not report a version"},
		{name: "malformed output", output: "dibs-mcp dev unknown", status: "WARN", message: "did not report a version"},
		{name: "release match", output: "dibs-mcp v1.2.3 (0000001)\n", cliVersion: "v1.2.3", cliRevision: "0000002", status: "ok", message: "dibs-mcp v1.2.3 at",
			health: &core.Health{Version: "v1.2.3", Revision: "0000003"}},
		{name: "dev full SHA versus short", output: "dibs-mcp dev (1112223)", cliVersion: "dev", cliRevision: "1112223", status: "ok", message: "dev (1112223)",
			health: &core.Health{Version: "dev", Revision: "1112223cc1100112233"}},
		{name: "CLI mismatch", output: "dibs-mcp v1.0.0 (unknown)", cliVersion: "v1.0.1", status: "WARN", message: "CLI version v1.0.1"},
		{name: "daemon mismatch", output: "dibs-mcp v1.0.0 (unknown)", cliVersion: "v1.0.0", status: "WARN", message: "daemon version v1.0.1",
			health: &core.Health{Version: "v1.0.1"}},
		{name: "CLI dev revision mismatch", output: "dibs-mcp dev (1112223)", cliVersion: "dev", cliRevision: "4445556", status: "WARN",
			message: "CLI revision 4445556"},
		{name: "daemon dev revision mismatch", output: "dibs-mcp dev (1112223)", cliVersion: "dev", cliRevision: "1112223", status: "WARN",
			message: "daemon revision 4445556aa", health: &core.Health{Version: "dev", Revision: "4445556aa"}},
		{name: "unknown dev revision", output: "dibs-mcp dev (unknown)", cliVersion: "dev", cliRevision: "4445556", status: "ok", message: "(unknown)",
			health: &core.Health{Version: "dev", Revision: "4445556aa"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &mcpProbeExec{mockExec: mockExec{cmdOut: []byte(tc.output), cmdErr: tc.probeErr}}
			result := evaluateMCPBinary(tc.health, e, tc.cliVersion, tc.cliRevision,
				func() (string, error) { return filepath.Join(dir, "not-installed", "dibs"), nil },
				func(name string) (string, error) {
					if name != "dibs-mcp" {
						t.Fatalf("looking up %q", name)
					}
					if tc.missing {
						return "", os.ErrNotExist
					}
					return path, nil
				}, os.Stat)
			if result.Name != "MCP binary" || result.Status != tc.status || !strings.Contains(result.Message, tc.message) {
				t.Fatalf("result = %+v, want %s and %q", result, tc.status, tc.message)
			}
			if tc.missing {
				if len(e.calls) != 0 || result.Hint != matchingMCPHint {
					t.Fatalf("missing binary was run or had unexpected hint: %+v, %+v", e.calls, result)
				}
			} else if !reflect.DeepEqual(e.calls, [][]string{{path, "--version"}}) || !strings.Contains(result.Message, path) {
				t.Fatalf("probe calls = %v, result = %+v", e.calls, result)
			}
		})
	}
}

func TestEvaluateMCPBinaryPrefersExecutableSibling(t *testing.T) {
	dir := t.TempDir()
	dibs, sibling := filepath.Join(dir, "dibs"), filepath.Join(dir, "dibs-mcp")
	for _, tc := range []struct {
		mode     os.FileMode
		fallback bool
	}{{0755, false}, {0644, true}} {
		if err := os.WriteFile(sibling, nil, tc.mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(sibling, tc.mode); err != nil {
			t.Fatal(err)
		}
		e := &mcpProbeExec{mockExec: mockExec{cmdOut: []byte("dibs-mcp dev (unknown)")}}
		gotFallback := false
		result := evaluateMCPBinary(nil, e, "dev", "unknown", func() (string, error) { return dibs, nil },
			func(string) (string, error) {
				gotFallback = true
				return "/fallback/bin/dibs-mcp", nil
			}, os.Stat)
		want := sibling
		if tc.fallback {
			want = "/fallback/bin/dibs-mcp"
		}
		if result.Status != "ok" || gotFallback != tc.fallback || !reflect.DeepEqual(e.calls, [][]string{{want, "--version"}}) {
			t.Fatalf("mode %o: result=%+v calls=%v", tc.mode, result, e.calls)
		}
	}
}

func TestEvaluateDuplicatesDetectsMCP(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(dir, "dibs-mcp"), []byte(dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	result := EvaluateDuplicates(mockExec{env: map[string]string{"PATH": strings.Join([]string{first, second}, string(os.PathListSeparator))}})
	if result.Status != "WARN" || !strings.Contains(result.Message, "Multiple dibs-mcp found") {
		t.Fatalf("result = %+v", result)
	}
}
