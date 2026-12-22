package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/bus-tracker/api/internal/config"
	"github.com/bus-tracker/api/internal/platform/attest"
	"github.com/bus-tracker/api/internal/platform/auth"
	"github.com/bus-tracker/api/internal/platform/logger"
	"github.com/bus-tracker/api/internal/platform/metrics"
	"github.com/bus-tracker/api/internal/platform/pubsub"
	"github.com/bus-tracker/api/internal/platform/ratelimit"
	"github.com/bus-tracker/api/internal/repository/postgres"
	"github.com/bus-tracker/api/internal/service"
	"github.com/bus-tracker/api/internal/transport/http/handler"
	"github.com/bus-tracker/api/internal/transport/http/router"
	"github.com/bus-tracker/api/internal/transport/ws"
	"github.com/prometheus/client_golang/prometheus"
)

func main() {
	log := logger.New(os.Stdout, slog.LevelInfo)

	cfg, err := config.Load()
	if err != nil {
		log.Error("startup configuration invalid", slog.String("error", err.Error()))
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := postgres.NewPool(ctx, cfg.DB)
	if err != nil {
		log.Error("database connection failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer pool.Close()

	// Single-instance in-memory runtime components (PostgreSQL-only persistence).
	limiter := ratelimit.NewMemoryLimiter(nil)
	ps := pubsub.NewMemoryPubSub()
	liveStore := pubsub.NewMemoryLivePositionStore()
	ticketStore := ws.NewMemoryTicketStore()
	log.Info("postgres-only mode enabled (in-memory rate limiter, pubsub, tickets, and live cache)")
	defer ps.Close()

	// Metrics
	promReg := prometheus.NewRegistry()
	appMetrics := metrics.New(promReg)

	// Repositories
	deviceRepo := postgres.NewDeviceRepo(pool)
	userRepo := postgres.NewUserRepo(pool)
	catalogRepo := postgres.NewCatalogRepo(pool)
	voteRepo := postgres.NewVoteRepo(pool)
	locationRepo := postgres.NewLocationRepo(pool)
	adminRepo := postgres.NewAdminRepo(pool)

	// Auth, OAuth & Attestation
	jwtMgr := auth.NewJWTManager(cfg.Auth.JWTSigningKey, cfg.Auth.JWTIssuer, cfg.Auth.AccessTokenTTL)
	oauthReg := auth.NewOAuthRegistry(
		auth.NewGoogleVerifier(cfg.Auth.GoogleClientID),
		auth.NewAppleVerifier(cfg.Auth.AppleClientID, nil),
	)
	attestVerifier := attest.NewCompositeVerifier(cfg.Auth.RequireAttestation, nil, nil)

	// Services
	authSvc := service.NewAuthService(cfg.Auth, deviceRepo, userRepo, adminRepo, jwtMgr, attestVerifier, oauthReg, nil)
	catalogSvc := service.NewCatalogService(catalogRepo, adminRepo)
	voteSvc := service.NewVoteService(voteRepo, deviceRepo, adminRepo, cfg.Votes.ApprovalTrustedVoters)
	locationSvc := service.NewLocationService(cfg.Trust, catalogRepo, locationRepo, deviceRepo, adminRepo, liveStore, ps, appMetrics, nil)
	adminSvc := service.NewAdminService(adminRepo, liveStore)

	// Background partition + retention + tier-metrics worker
	worker := service.NewMaintenanceWorker(locationRepo, deviceRepo, cfg.DB.RetentionDays, appMetrics, log)
	workerCtx, cancelWorker := context.WithCancel(context.Background())
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		worker.Run(workerCtx)
	}()

	// WebSocket Hub
	wsHub := ws.NewHub(cfg.WS, ps, appMetrics, log)

	// HTTP Router
	engine, err := router.New(cfg, jwtMgr, limiter, appMetrics, promReg, log, router.Handlers{
		Health:       handler.NewHealthHandler(pool),
		Auth:         handler.NewAuthHandler(authSvc),
		Catalog:      handler.NewCatalogHandler(catalogSvc, locationSvc),
		VoteLocation: handler.NewVoteLocationHandler(voteSvc, locationSvc, adminSvc, cfg.Auth.IPHashSecret),
		Admin:        handler.NewAdminHandler(adminSvc),
		WS: handler.NewWSHandler(
			cfg.WS,
			cfg.IsProduction(),
			cfg.Auth.RequireAttestation,
			cfg.Auth.IPHashSecret,
			ticketStore,
			wsHub,
			limiter,
			locationSvc,
			appMetrics,
			log,
		),
	})
	if err != nil {
		log.Error("router setup failed", slog.String("error", err.Error()))
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           engine,
		ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
		ReadTimeout:       cfg.HTTP.ReadTimeout,
		WriteTimeout:      cfg.HTTP.WriteTimeout,
		IdleTimeout:       cfg.HTTP.IdleTimeout,
		MaxHeaderBytes:    cfg.HTTP.MaxHeaderBytes,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("http server listening", slog.String("addr", cfg.HTTP.Addr), slog.String("env", cfg.AppEnv))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		log.Info("shutdown signal received")
	case err := <-errCh:
		log.Error("http server error", slog.String("error", err.Error()))
	}

	// Graceful shutdown: stop background worker, close WS connections, drain HTTP requests.
	cancelWorker()
	<-workerDone

	wsHub.Close()

	shutCtx, cancelShut := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
	defer cancelShut()
	if err := srv.Shutdown(shutCtx); err != nil {
		log.Error("graceful http shutdown failed", slog.String("error", err.Error()))
	}
	log.Info("shutdown complete")
}
