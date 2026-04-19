package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"github.com/blaze-ci/blaze/internal/api"
	"github.com/blaze-ci/blaze/internal/config"
	ghwebhook "github.com/blaze-ci/blaze/internal/github"
	"github.com/blaze-ci/blaze/internal/githubapp"
	"github.com/blaze-ci/blaze/internal/launcher"
	"github.com/blaze-ci/blaze/internal/orchestrator"
	"github.com/blaze-ci/blaze/internal/pool"
	"github.com/blaze-ci/blaze/internal/storage"
)

func main() {
	_ = godotenv.Load()

	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config", "err", err)
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	pgPool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("connect postgres", "err", err)
		os.Exit(1)
	}
	defer pgPool.Close()

	if err := pgPool.Ping(ctx); err != nil {
		slog.Error("ping postgres", "err", err)
		os.Exit(1)
	}

	store := storage.New(pgPool)

	if n, err := store.PurgeStaleRunners(ctx, cfg.HostID); err != nil {
		slog.Error("purge stale runners", "err", err)
	} else {
		slog.Info("purged stale runners", "count", n, "current_host_id", cfg.HostID)
	}

	var runnerLauncher launcher.Launcher
	switch {
	case cfg.HTTPLauncherEnabled():
		ghApp, err := githubapp.New(cfg.GitHubAppID, cfg.GitHubPrivateKeyPath)
		if err != nil {
			slog.Error("init github app", "err", err)
			os.Exit(1)
		}
		runnerLauncher = launcher.NewHTTP(launcher.HTTPLauncherConfig{
			BaseURL: cfg.HostAgentURL,
			Token:   cfg.HostAgentToken,
			HostID:  cfg.HostID,
			GH:      ghApp,
			Store:   store,
		})
		slog.Info("using HTTP launcher", "host_agent", cfg.HostAgentURL, "host_id", cfg.HostID)
	case cfg.SSHLauncherEnabled():
		ghApp, err := githubapp.New(cfg.GitHubAppID, cfg.GitHubPrivateKeyPath)
		if err != nil {
			slog.Error("init github app", "err", err)
			os.Exit(1)
		}
		runnerLauncher = launcher.NewSSH(launcher.SSHLauncherConfig{
			Host:    cfg.HostAddr,
			User:    cfg.HostSSHUser,
			KeyPath: cfg.HostSSHKey,
			GH:      ghApp,
			Store:   store,
		})
		slog.Info("using SSH launcher", "host", cfg.HostAddr)
	default:
		runnerLauncher = launcher.NewMock(store)
		slog.Info("using mock launcher — set BLAZE_HOST_AGENT_URL/TOKEN (preferred) or BLAZE_HOST_ADDR/SSH_KEY to enable real launcher")
	}

	orch := orchestrator.New(store, runnerLauncher)
	go orch.Run(ctx)

	if cfg.WarmPoolEnabled() {
		classes := map[string]pool.ClassConfig{}
		for label, target := range cfg.WarmPoolSizes {
			if target <= 0 {
				continue
			}
			vcpu, ram, ok := orchestrator.ClassSpec(label)
			if !ok {
				slog.Warn("pool class ignored — unknown label", "label", label)
				continue
			}
			classes[label] = pool.ClassConfig{
				Label:  label,
				VCPU:   vcpu,
				RAMMiB: ram,
				Target: target,
			}
		}
		if len(classes) > 0 {
			mgr := pool.New(store, runnerLauncher, cfg.WarmPoolRepo, cfg.WarmPoolInstallationID, classes)
			if len(cfg.SnapshotClasses) > 0 {
				mgr.SetSnapshotClasses(cfg.SnapshotClasses)
				slog.Info("snapshot resume enabled for pool classes",
					"snapshot_classes", keys(cfg.SnapshotClasses),
				)
			}
			go mgr.Run(ctx)
			slog.Info("warm pool enabled",
				"repo", cfg.WarmPoolRepo,
				"installation_id", cfg.WarmPoolInstallationID,
				"classes", len(classes),
			)
		} else {
			slog.Warn("warm pool configured but no valid classes after label lookup")
		}
	}

	webhookHandler := ghwebhook.NewHandler(cfg.GitHubWebhookSecret, store, orch)
	apiHandler := api.New(store)

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := pgPool.Ping(r.Context()); err != nil {
			http.Error(w, "unhealthy", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})

	r.Post("/webhook/github", webhookHandler.ServeHTTP)
	apiHandler.Mount(r)

	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      r,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	go func() {
		slog.Info("controlplane listening", "port", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("http server", "err", err)
			cancel()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	_ = srv.Shutdown(shutdownCtx)
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
