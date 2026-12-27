package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/abevz/dibs/internal/build"
	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/update"
	"github.com/charmbracelet/x/term"
)

func (app *App) runUpdate(ctx context.Context, _ *client.Client, args []string) error {
	source := update.DefaultSource()
	command := update.Command{Version: build.Version, Source: source, Cache: update.DefaultCache(), Installer: update.Installer{Bindir: update.DefaultBindir(), Source: source}, Out: app.stdout, Err: app.stderr, In: app.stdin, JSON: app.jsonOutput, Interactive: !app.jsonOutput && term.IsTerminal(app.stdin.Fd()) && isTerminal(app.stderr), Restart: func(ctx context.Context, version string) error {
		return update.RestartDaemon(ctx, app.cfg.SocketPath, version)
	}}
	code, err := command.Run(ctx, args)
	if err == nil && code != 0 {
		return exitStatus(code)
	}
	return err
}

func (app *App) updateNotice(footer bool) string {
	return update.DefaultCache().Notice(update.NoticeOptions{Current: build.Version, Args: app.args, TTY: isTerminal(app.stderr), JSON: app.jsonOutput, Footer: footer, NoNotifier: os.Getenv("DIBS_NO_UPDATE_NOTIFIER") == "1", Child: os.Getenv("DIBS_ISSUE_ID") != "" || os.Getenv("DIBS_LEASE_TOKEN") != "" || os.Getenv("DIBS_LEASE_TOKEN_FILE") != "", Now: time.Now()})
}

func (app *App) printUpdateNotice() {
	if line := app.updateNotice(false); line != "" {
		fmt.Fprintln(app.stderr, line)
	}
}
