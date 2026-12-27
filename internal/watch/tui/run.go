package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/abevz/dibs/internal/build"
	"github.com/abevz/dibs/internal/update"
	"github.com/abevz/dibs/internal/watch"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"
)

// Run owns the terminal until quit or cancellation of the signal context.
func Run(ctx context.Context, source InteractiveSource, flags watch.Flags) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	footer := update.DefaultCache().Notice(update.NoticeOptions{
		Current: build.Version, Args: []string{"watch"}, Footer: true, Now: time.Now(),
		TTY: term.IsTerminal(os.Stderr.Fd()), NoNotifier: os.Getenv("DIBS_NO_UPDATE_NOTIFIER") == "1",
		Child: os.Getenv("DIBS_ISSUE_ID") != "" || os.Getenv("DIBS_LEASE_TOKEN") != "" || os.Getenv("DIBS_LEASE_TOKEN_FILE") != "",
	})
	model := NewModel(ctx, source, Options{
		Project: flags.Project, Interval: flags.Interval, Viewer: ResolveViewer(flags.Viewer, os.Getenv("DIBS_ACTOR")),
		Wrap: wrapTerminal(), Footer: footer, CopyTo: os.Stdout,
	})
	_, err := tea.NewProgram(model, tea.WithAltScreen(), tea.WithContext(ctx), tea.WithoutSignalHandler()).Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil
	}
	return err
}

// Match the CLI framing policy even when dibs-tui is launched directly.
func wrapTerminal() bool {
	switch os.Getenv("DIBS_UNTRUSTED_DELIMITERS") {
	case "never":
		return false
	case "", "auto":
		for _, key := range []string{
			"DIBS_LEASE_TOKEN", "DIBS_LEASE_TOKEN_FILE", "DIBS_ISSUE_ID", "DIBS_ACTOR",
			"CLAUDECODE", "CODEX_SANDBOX", "CODEX_THREAD_ID", "CODEX_CI", "CI",
		} {
			if os.Getenv(key) != "" {
				return true
			}
		}
		return automationAncestor()
	default:
		return true
	}
}

func automationAncestor() bool {
	for pid := os.Getppid(); pid > 1; {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			break
		}
		stat := string(data)
		start, end := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
		if start < 0 || end <= start {
			break
		}
		switch stat[start+1 : end] {
		case "agy", "claude", "codex":
			return true
		}
		fields := strings.Fields(stat[end+1:])
		if len(fields) < 2 {
			break
		}
		next, err := strconv.Atoi(fields[1])
		if err != nil || next == pid {
			break
		}
		pid = next
	}
	return false
}
