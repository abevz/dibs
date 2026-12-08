package doctor

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/abevz/dibs/internal/build"
	"github.com/abevz/dibs/internal/core"
)

const matchingMCPHint = "Install matching dibs, dibsd, and dibs-mcp binaries (for source builds: make build-install)"

func EvaluateMCPBinary(h *core.Health, e OSExec) Result {
	return evaluateMCPBinary(h, e, build.Version, build.ShortRevision(), os.Executable, exec.LookPath, os.Stat)
}

func evaluateMCPBinary(h *core.Health, e OSExec, cliVersion, cliRevision string,
	dibsExecutable func() (string, error), lookPath func(string) (string, error), stat func(string) (os.FileInfo, error),
) Result {
	const name = "MCP binary"
	var path string
	if dibs, err := dibsExecutable(); err == nil && dibs != "" {
		sibling := filepath.Join(filepath.Dir(dibs), "dibs-mcp")
		if info, err := stat(sibling); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			path = sibling
		}
	}
	if path == "" {
		var err error
		path, err = lookPath("dibs-mcp")
		if err != nil || path == "" {
			return Result{Name: name, Status: "WARN",
				Message: "dibs-mcp not found alongside dibs or in PATH", Hint: matchingMCPHint}
		}
	}
	out, err := e.Command(path, "--version")
	version, revision, valid := parseMCPVersion(string(out))
	if err != nil || !valid {
		return Result{Name: name, Status: "WARN",
			Message: fmt.Sprintf("dibs-mcp at %s did not report a version", path), Hint: matchingMCPHint}
	}

	var differing []string
	if version != cliVersion {
		differing = append(differing, "CLI version "+cliVersion)
	}
	if h != nil && h.Version != "" && version != h.Version {
		differing = append(differing, "daemon version "+h.Version)
	}
	if len(differing) > 0 {
		return Result{Name: name, Status: "WARN",
			Message: fmt.Sprintf("dibs-mcp version %s at %s differs from %s", version, path, strings.Join(differing, " and ")),
			Hint:    matchingMCPHint + ", then restart dibsd and your MCP client"}
	}

	if version == "dev" {
		if differentBuildRevision(revision, cliRevision) {
			differing = append(differing, "CLI revision "+cliRevision)
		}
		if h != nil && differentBuildRevision(revision, h.Revision) {
			differing = append(differing, "daemon revision "+h.Revision)
		}
		if len(differing) > 0 {
			return Result{Name: name, Status: "WARN",
				Message: fmt.Sprintf("dibs-mcp dev revision %s at %s differs from %s", revision, path, strings.Join(differing, " and ")),
				Hint:    "Rebuild and reinstall matching binaries with make build-install, then restart dibsd and your MCP client"}
		}
		version += " (" + revision + ")"
	}
	return Result{Name: name, Status: "ok", Message: fmt.Sprintf("dibs-mcp %s at %s", version, path)}
}

func parseMCPVersion(output string) (version, revision string, ok bool) {
	line := strings.TrimSpace(output)
	fields := strings.Fields(line)
	if strings.ContainsAny(line, "\r\n") || len(fields) != 3 || fields[0] != "dibs-mcp" {
		return "", "", false
	}
	revision, opens := strings.CutPrefix(fields[2], "(")
	revision, closes := strings.CutSuffix(revision, ")")
	return fields[1], revision, opens && closes && revision != "" && !strings.ContainsAny(revision, "()")
}

func differentBuildRevision(a, b string) bool {
	return a != "" && b != "" && a != "unknown" && b != "unknown" &&
		!strings.HasPrefix(a, b) && !strings.HasPrefix(b, a)
}
