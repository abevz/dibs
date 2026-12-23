package main

import (
	"context"
	"encoding/json"
	"os"

	"github.com/abevz/dibs/internal/ghsync"
	"github.com/abevz/dibs/internal/github"
)

func runPRComments(ctx context.Context, gh github.Client, source string) error {
	ref, err := github.ParsePullRef(source)
	if err != nil {
		return argumentError(err.Error())
	}
	result, err := ghsync.ListPRComments(ctx, gh, ref)
	if err != nil {
		return err
	}
	if jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	printCLIRead(result.Text())
	return nil
}
