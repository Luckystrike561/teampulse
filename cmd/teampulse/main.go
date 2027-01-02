// Command teampulse serves a dashboard of the GitHub pull request activity
// of your repositories: who to check in with, what is stuck and how people work.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // team.time_zone must resolve in a container image without zoneinfo

	"github.com/Luckystrike561/teampulse/internal/collector"
	"github.com/Luckystrike561/teampulse/internal/config"
	"github.com/Luckystrike561/teampulse/internal/github"
	"github.com/Luckystrike561/teampulse/internal/health"
	"github.com/Luckystrike561/teampulse/internal/mcpserver"
	"github.com/Luckystrike561/teampulse/internal/store"
	"github.com/Luckystrike561/teampulse/internal/web"
	"github.com/Luckystrike561/teampulse/internal/webhook"
)

const shutdownTimeout = 10 * time.Second

// version is set at build time with -ldflags "-X main.version=v0.1.0".
var version = "dev"

func main() {
	if err := run(); err != nil {
		slog.Error("teampulse stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", "", "path to a YAML config file")
	showVersion := flag.Bool("version", false, "print the version and exit")

	flag.Parse()

	if *showVersion {
		_, err := fmt.Fprintln(os.Stdout, versionLine(version))

		return err
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.Open(ctx, cfg.Database.Path)
	if err != nil {
		return fmt.Errorf("couldn't open database %s: %w", cfg.Database.Path, err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			slog.Error("couldn't close database", "error", err)
		}
	}()

	source := github.NewClient(cfg.GitHub.Token, github.WithEndpoint(cfg.GitHub.Endpoint),
		github.WithRateLimitReserve(cfg.GitHub.RateLimitReservePercent))

	scopes := collector.FixedScope(cfg.GitHub.Scope)
	if cfg.GitHub.Scope == config.ScopeViewer {
		scopes = source.ListViewerScopes
	}

	sync := collector.NewCollector(source, db, scopes,
		collector.WithHistory(time.Duration(cfg.Sync.HistoryDays)*24*time.Hour))
	go sync.Run(ctx, cfg.Sync.Interval)

	mux, err := newMux(cfg, db, sync)
	if err != nil {
		return err
	}

	return serve(ctx, &http.Server{
		Addr:              cfg.Server.ListenAddress,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	})
}

func versionLine(version string) string {
	return "teampulse " + version
}

func newMux(cfg *config.Config, db *store.Store, sync *collector.Collector) (*http.ServeMux, error) {
	server, err := web.NewServer(db, sync, web.Settings{
		Location:         cfg.Team.Location,
		Members:          cfg.Team.Members,
		QuietWorkingDays: cfg.Team.QuietWorkingDays,
		StuckAfter:       cfg.Team.StuckAfter,
	})
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	server.Routes(mux)
	health.NewServer(db).Routes(mux)

	if cfg.Server.WebhookSecret != "" {
		mux.Handle("POST /webhook", webhook.NewHandler(sync, cfg.Server.WebhookSecret))
	}

	mux.Handle("/mcp", mcpHandler(cfg, db, sync))

	return mux, nil
}

func mcpHandler(cfg *config.Config, store mcpserver.Store, syncer mcpserver.Syncer) http.Handler {
	handler := mcpserver.NewServer(store, syncer, mcpserver.Settings{
		Location:         cfg.Team.Location,
		Members:          cfg.Team.Members,
		QuietWorkingDays: cfg.Team.QuietWorkingDays,
		StuckAfter:       cfg.Team.StuckAfter,
	}).Handler()
	if cfg.Server.MCPToken == "" {
		return handler
	}

	return mcpserver.RequireBearerToken(cfg.Server.MCPToken, handler)
}

func serve(ctx context.Context, server *http.Server) error {
	failed := make(chan error, 1)

	go func() {
		slog.Info("listening", "address", server.Addr)

		failed <- server.ListenAndServe()
	}()

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("couldn't shut down: %w", err)
	}

	return nil
}
