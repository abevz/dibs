package main

import (
	"fmt"
	"io"
	"os"

	"github.com/abevz/dibs/internal/untrusted"
	"github.com/charmbracelet/x/term"
)

func (app *App) printCLIRead(text string) {
	fmt.Fprintln(app.stdout, formatCLIRead(text, isTerminal(app.stdout), hasKnownAgentAncestor))
}

func formatCLIRead(text string, terminal bool, agentAncestor func() bool) string {
	if shouldWrapCLIRead(terminal, agentAncestor) {
		return untrusted.Wrap(text)
	}
	return text
}

func shouldWrapCLIRead(terminal bool, agentAncestor func() bool) bool {
	if terminal {
		switch os.Getenv("DIBS_UNTRUSTED_DELIMITERS") {
		case "never":
			return false
		case "", "auto":
			if !hasAutomationEnv() && !agentAncestor() {
				return false
			}
		}
	}
	return true
}

func hasAutomationEnv() bool {
	for _, name := range []string{
		"DIBS_LEASE_TOKEN", "DIBS_LEASE_TOKEN_FILE", "DIBS_ISSUE_ID", "DIBS_ACTOR",
		"CLAUDECODE", "CODEX_SANDBOX", "CODEX_THREAD_ID", "CODEX_CI", "CI",
	} {
		if os.Getenv(name) != "" {
			return true
		}
	}
	return false
}

func hasKnownAgentAncestor() bool {
	return findParentProcess(func(name string) bool {
		switch name {
		case "agy", "claude", "codex":
			return true
		default:
			return false
		}
	}) != ""
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(f.Fd())
}
