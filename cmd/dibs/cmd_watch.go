package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/watch"
)

var watchViewerName = regexp.MustCompile(`^[a-z0-9._-]{1,64}$`)

func runWatch(ctx context.Context, c *client.Client, args []string) error {
	var project, viewer string
	interval := watch.DefaultResyncInterval
	once := jsonOutput
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--project":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return argumentError("--project requires a key")
			}
			project = args[i+1]
			i++
		case "--as":
			if i+1 >= len(args) {
				return argumentError("--as requires a viewer name")
			}
			viewer = strings.ToLower(strings.TrimSpace(args[i+1]))
			if viewer == "" || strings.HasPrefix(viewer, "-") {
				return argumentError("--as requires a viewer name")
			}
			if !watchViewerName.MatchString(viewer) {
				return argumentError("--as requires a valid viewer name")
			}
			i++
		case "--interval":
			if i+1 >= len(args) {
				return argumentError("--interval requires a duration")
			}
			parsed, err := parseWatchInterval(args[i+1])
			if err != nil {
				return err
			}
			interval = parsed
			i++
		case "--once":
			once = true
		default:
			return argumentError("unknown watch flag: " + args[i])
		}
	}
	if once {
		svc := watch.New(c, project)
		snapshot, err := svc.Refresh(ctx, time.Now())
		if err != nil {
			return err
		}
		if jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(snapshot)
		}
		printCLIRead(watch.RenderOnce(snapshot, time.Now()))
		if line := updateNotice(true); line != "" {
			fmt.Fprintln(os.Stderr, line)
		}
		return nil
	}
	if !terminalDevice(os.Stdin) || !terminalDevice(os.Stdout) {
		return argumentError("watch requires a terminal; use --once or --json for one snapshot")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	model := watch.NewModel(ctx, c, watch.Options{
		Project: project, Interval: interval, Viewer: watch.ResolveViewer(viewer, os.Getenv("DIBS_ACTOR")),
		Wrap:   shouldWrapCLIRead(term.IsTerminal(os.Stdout.Fd()), hasKnownAgentAncestor),
		Footer: updateNotice(true), CopyTo: os.Stdout,
	})
	_, err := tea.NewProgram(model, tea.WithAltScreen(), tea.WithContext(ctx)).Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil
	}
	return err
}

const minWatchInterval = 2 * time.Second

func parseWatchInterval(value string) (time.Duration, error) {
	interval, err := time.ParseDuration(value)
	if err != nil || interval < minWatchInterval {
		return 0, argumentError("--interval requires a duration of at least " + minWatchInterval.String() + ", for example 30s or 5m")
	}
	return interval, nil
}

func terminalDevice(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
