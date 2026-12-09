package main

import (
	"fmt"
	"os"

	"github.com/abevz/dibs/internal/untrusted"
	"github.com/charmbracelet/x/term"
)

func printCLIRead(text string) {
	fmt.Println(formatCLIRead(text, term.IsTerminal(os.Stdout.Fd()), hasKnownAgentAncestor))
}

func formatCLIRead(text string, terminal bool, agentAncestor func() bool) string {
	if terminal {
		switch os.Getenv("DIBS_UNTRUSTED_DELIMITERS") {
		case "never":
			return text
		case "", "auto":
			if !hasAutomationEnv() && !agentAncestor() {
				return text
			}
		}
	}
	return untrusted.Wrap(text)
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
