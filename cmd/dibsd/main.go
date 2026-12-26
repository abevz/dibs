package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"path/filepath"

	"github.com/abevz/dibs/internal/api"
	"github.com/abevz/dibs/internal/build"
	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/daemonlog"
	"github.com/abevz/dibs/internal/store/sqlite"
	"github.com/abevz/dibs/internal/update"
	"github.com/abevz/dibs/migrations"
)

func main() {
	// Restrict newly created DB/WAL/SHM/lock files. The Unix socket is
	// deliberately widened to 0660 after listen according to the local trust
	// contract.
	syscall.Umask(0o077)
	cfg := config.Default()

	var logOutput io.Writer = os.Stderr
	if os.Getenv("DIBS_INTERNAL_AUTOSTART") == "1" {
		output, err := daemonlog.Open(daemonlog.Path(cfg.SocketPath))
		if err != nil {
			fmt.Fprintf(os.Stderr, "open daemon log: %v\n", err)
			os.Exit(1)
		}
		defer output.Close()
		logOutput = output
	}
	logger := slog.New(slog.NewTextHandler(logOutput, &slog.HandlerOptions{
		Level: cfg.SlogLevel(),
	}))

	if _, err := config.MaxAutoAttempts(); err != nil {
		logger.Error("invalid attempt cap configuration", "error", err)
		os.Exit(1)
	}

	// Ensure database directory exists before opening.
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o700); err != nil {
		logger.Error("failed to create database directory", "error", err)
		os.Exit(1)
	}
	if cfg.UsesDefaultDBPath() {
		if err := os.Chmod(filepath.Dir(cfg.DBPath), 0o700); err != nil {
			logger.Error("failed to restrict database directory", "error", err)
			os.Exit(1)
		}
	}
	dbLock, err := api.AcquireDatabaseLock(cfg.DBPath)
	if err != nil {
		logger.Error("failed to acquire database ownership", "error", err)
		os.Exit(1)
	}
	defer dbLock.Close()

	// Open database and run migrations.
	db, err := sqlite.Open(cfg.DBPath)
	if err != nil {
		logger.Error("failed to open database", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	if err := sqlite.VerifyKnownMigrations(context.Background(), db, migrations.FS); err != nil {
		logger.Error("failed to verify migration state", "error", err)
		os.Exit(1)
	}

	if err := sqlite.Migrate(context.Background(), db, migrations.FS); err != nil {
		logger.Error("failed to run migrations", "error", err)
		os.Exit(1)
	}
	cfg.SingletonLockHeld = true
	cfg.MigrationsVerifiedAtStartup = true
	cfg.IntegrityVerifiedAtStartup = true

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if update.NotifierEnabled() {
		go update.RefreshLoop(ctx, build.Version)
	}

	st := sqlite.NewStore(db)
	if err := api.RunDaemon(ctx, logger, cfg, st); err != nil {
		logger.Error("daemon failed", "error", err)
		os.Exit(1)
	}
}
