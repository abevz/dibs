package main

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/abevz/dibs/internal/ghsync"
	"github.com/abevz/dibs/internal/github"
)

func (app *App) runPRComments(ctx context.Context, gh github.Client, source string) error {
	ref, err := github.ParsePullRef(source)
	if err != nil {
		return argumentError(err.Error())
	}
	result, err := ghsync.ListPRComments(ctx, gh, ref)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		return json.NewEncoder(app.stdout).Encode(result)
	}
	app.printCLIRead(githubDisplayText(result.Text()))
	return nil
}

// Filter terminal controls only for human-readable output. Keep the
// stored snapshot and structured responses byte-for-byte intact.
func githubDisplayText(text string) string {
	return strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.Is(unicode.Bidi_Control, r) {
			return ' '
		}
		return r
	}, strings.ReplaceAll(text, "\r\n", "\n"))
}
