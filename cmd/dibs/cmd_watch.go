package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/watch"
)

func runWatch(ctx context.Context, c *client.Client, args []string) error {
	flags, err := watch.ParseFlags(args)
	if err != nil {
		return argumentError(err.Error())
	}
	if flags.Once || jsonOutput {
		svc := watch.New(c, flags.Project)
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
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		return argumentError("watch requires a terminal; use --once or --json for one snapshot")
	}
	exe, _ := os.Executable()
	path, err := findWatchTUI(exe)
	if err != nil {
		return err
	}
	return syscall.Exec(path, append([]string{path}, args...), os.Environ())
}

func findWatchTUI(exe string) (string, error) {
	if exe != "" {
		sibling := filepath.Join(filepath.Dir(exe), "dibs-tui")
		if path, err := exec.LookPath(sibling); err == nil {
			return path, nil
		}
	}
	if path, err := exec.LookPath("dibs-tui"); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("interactive watch requires dibs-tui next to dibs or on PATH; install dibs-tui or use dibs watch --once or dibs watch --json")
}
