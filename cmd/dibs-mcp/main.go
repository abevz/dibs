package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/abevz/dibs/internal/build"
	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/mcp"
)

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Printf("dibs-mcp %s (%s)\n", build.Version, build.ShortRevision())
		return
	}
	operator := flag.Bool("operator", false, "enable authenticated operator tools")
	tools := flag.String("tools", os.Getenv("DIBS_MCP_TOOLS"), "additional groups: discussions, artifacts, github, workflow or all (core always enabled)")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(1)
	}
	cfg := config.Default()
	actor := config.EnvOrDefault("DIBS_ACTOR", "")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	token := config.EnvOrDefault("DIBS_OPERATOR_TOKEN", "")
	_ = os.Unsetenv("DIBS_OPERATOR_TOKEN")
	coordinator := client.New(cfg.SocketPath)
	server := mcp.NewServer(coordinator, actor, build.Revision)
	if err := server.ConfigureTools(*tools); err != nil {
		fmt.Fprintln(os.Stderr, "dibs-mcp:", err)
		os.Exit(1)
	}
	if err := server.ConfigureSession(cfg.SocketPath); err != nil {
		fmt.Fprintln(os.Stderr, "dibs-mcp: cannot open private session store")
		os.Exit(1)
	}
	if *operator {
		if token == "" {
			fmt.Fprintln(os.Stderr, "dibs-mcp --operator requires DIBS_OPERATOR_TOKEN in its separate operator environment")
			os.Exit(1)
		}
		coordinator.SetOperatorToken(token)
		server.EnableOperatorControl()
	}
	if err := server.Run(ctx, os.Stdin, os.Stdout); err != nil && err != context.Canceled {
		fmt.Fprintf(os.Stderr, "dibs-mcp: %v\n", err)
		os.Exit(1)
	}
}
