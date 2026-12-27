package main

import (
	_ "embed"
	"fmt"
	"strings"
)

//go:embed agent-protocol-v1.md
var protocolDoc string

// The introduction is the quick reference. Each topic is a level-two
// section, including any nested headings, in the same canonical document.
var protocolTopics = map[string]string{
	"recovery": "Recovery",
	"operator": "Operator recovery and control",
	"github":   "Working from GitHub issues",
}

func (app *App) runProtocol(args []string) error {
	text := protocolDoc
	if len(args) != 0 {
		if args[0] == "--full" {
			fmt.Fprint(app.stdout, text)
			return nil
		}
		heading := "## " + protocolTopics[args[0]] + "\n"
		_, body, found := strings.Cut(text, "\n"+heading)
		if !found {
			return fmt.Errorf("missing protocol section %q", args[0])
		}
		text = heading + body
	}
	section, _, _ := strings.Cut(text, "\n## ")
	fmt.Fprintln(app.stdout, strings.TrimSpace(section))
	return nil
}
