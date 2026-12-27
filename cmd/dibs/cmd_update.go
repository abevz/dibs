package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/abevz/dibs/internal/build"
	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/update"
	"github.com/charmbracelet/x/term"
)

func (app *App) runUpdate(ctx context.Context, cfg config.Config, args []string) (int, error) {
	source := update.DefaultSource()
	command := update.Command{Version: build.Version, Source: source, Cache: update.DefaultCache(), Installer: update.Installer{Bindir: update.DefaultBindir(), Source: source}, Out: app.stdout, Err: app.stderr, In: app.stdin, JSON: app.jsonOutput, Interactive: !app.jsonOutput && term.IsTerminal(app.stdin.Fd()) && isTerminal(app.stderr), Restart: func(ctx context.Context, version string) error {
		return update.RestartDaemon(ctx, cfg.SocketPath, version)
	}}
	return command.Run(ctx, args)
}

func (app *App) updateNotice(footer bool) string {
	return update.DefaultCache().Notice(update.NoticeOptions{Current: build.Version, Args: app.args, TTY: isTerminal(app.stderr), JSON: app.jsonOutput, Footer: footer, NoNotifier: os.Getenv("DIBS_NO_UPDATE_NOTIFIER") == "1", Child: os.Getenv("DIBS_ISSUE_ID") != "" || os.Getenv("DIBS_LEASE_TOKEN") != "" || os.Getenv("DIBS_LEASE_TOKEN_FILE") != "", Now: time.Now()})
}

func (app *App) printUpdateNotice() {
	if line := app.updateNotice(false); line != "" {
		fmt.Fprintln(app.stderr, line)
	}
}
