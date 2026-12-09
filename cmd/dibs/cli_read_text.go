package main

import (
	"fmt"
	"os"

	"github.com/abevz/dibs/internal/untrusted"
	"github.com/charmbracelet/x/term"
)

func printCLIRead(text string) {
	fmt.Println(formatCLIRead(text, term.IsTerminal(os.Stdout.Fd())))
}

func formatCLIRead(text string, terminal bool) string {
	if terminal && os.Getenv("DIBS_FORCE_UNTRUSTED_DATA") != "1" {
		return text
	}
	return untrusted.Wrap(text)
}
