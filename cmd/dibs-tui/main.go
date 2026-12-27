package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/abevz/dibs/internal/build"
	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/firstuse"
	"github.com/abevz/dibs/internal/watch"
	"github.com/abevz/dibs/internal/watch/tui"
	"github.com/charmbracelet/x/term"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "dibs-tui:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 {
		switch args[0] {
		case "--version":
			fmt.Printf("dibs-tui %s (%s)\n", build.Version, build.ShortRevision())
			return nil
		case "-h", "--help":
			fmt.Println(`Usage: dibs-tui [--project KEY] [--as VIEWER] [--interval DURATION]
       dibs-tui --version | --help

Open the read-only watch board. Viewer defaults to DIBS_ACTOR then owner.
Full refresh defaults to 1m (minimum 2s). Press ? for keys or q to quit.
For snapshots use dibs watch --once or dibs watch --json.`)
			return nil
		}
	}
	flags, err := watch.ParseFlags(args)
	if err != nil {
		return err
	}
	if flags.Once || !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		return fmt.Errorf("interactive terminal required; use dibs watch --once or dibs watch --json for snapshots")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg := config.Default()
	if _, err := firstuse.EnsureDaemon(ctx, cfg, firstuse.FindDaemon()); err != nil {
		return err
	}
	return tui.Run(ctx, client.New(cfg.SocketPath), flags)
}
