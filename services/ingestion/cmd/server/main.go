// Command server runs the ingestion service; `server replay` re-publishes stored events.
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

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/uigs/ingestion/internal/config"
	"github.com/uigs/ingestion/internal/handlers"
	"github.com/uigs/ingestion/internal/migrations"
	"github.com/uigs/ingestion/internal/outbox"
	"github.com/uigs/ingestion/internal/queue"
	"github.com/uigs/ingestion/internal/repository"
	"github.com/uigs/pkg/auth"
	"github.com/uigs/pkg/envx"
	"github.com/uigs/pkg/httpx"
	"github.com/uigs/pkg/redisx"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	var err error
	if len(os.Args) > 1 && os.Args[1] == "replay" {
		err = runReplay(logger, os.Args[2:])
	} else {
		err = run(logger)
	}
	if err != nil {
		logger.Error("ingestion exited", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	version, err := migrations.Up(cfg.PostgresURL)
	if err != nil {
		return err
	}
	logger.Info("database schema ready", "version", version)

	repo, err := repository.NewPostgresRepository(ctx, cfg.PostgresURL)
	if err != nil {
		return err
	}
	defer repo.Close()

	publisher, err := queue.NewRabbitMQPublisher(cfg.RabbitMQURL, logger)
	if err != nil {
		return err
	}
	defer publisher.Close()

	limiter, idem, rdb := connectRedis(ctx, cfg.RedisURL, logger)
	if rdb != nil {
		defer rdb.Close()
	}

	tokens, err := auth.NewTokens(cfg.JWTSecret, cfg.AccessTTL)
	if err != nil {
		return err
	}

	relay := outbox.NewRelay(repo, publisher.Publish, logger)
	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		relay.Run(ctx)
	}()

	ingest := handlers.NewIngestHandler(repo, relay, limiter, idem, handlers.IngestLimits{PerMinute: cfg.IngestPerMinute}, logger)
	demoID := ""
	if cfg.DemoEnabled {
		demoID = config.DemoUserID
	}
	authH, err := handlers.NewAuthHandler(repo, tokens,
		handlers.AuthConfig{RefreshTTL: cfg.RefreshTTL, Cookies: handlers.CookieConfig{Secure: cfg.CookieSecure}, DemoUserID: demoID},
		limiter, logger)
	if err != nil {
		return err
	}

	authOpts := auth.Options{}
	if cfg.AllowAnonymous {
		authOpts.AnonymousUserID = config.DemoUserID
		logger.Warn("ALLOW_ANONYMOUS_DEV is on: requests without a token act as the demo user")
	}
	requireAuth := auth.Require(tokens, authOpts)

	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	// Gin trusts every proxy by default, which lets clients pick their own IP and
	// dodge per-IP rate limits.
	if err := router.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return fmt.Errorf("TRUSTED_PROXIES: %w", err)
	}
	// ClientIP resolves the visitor's IP into a header only it can set; ClientIP() then reads it.
	router.TrustedPlatform = httpx.ResolvedClientIPHeader
	if cfg.ProxySecret == "" && cfg.AppEnv == envx.Production {
		logger.Warn("PROXY_SECRET not set: visitors through the frontend share its IP for rate limits")
	}
	router.Use(httpx.ClientIP(cfg.ProxySecret, cfg.ClientIPHeader), httpx.Recovery(logger), httpx.Logger(logger), httpx.NoStore(), httpx.CORS(cfg.AllowedOrigins))
	// Blocks login CSRF: a foreign site making a visitor's browser sign in (e.g. as the demo user).
	crossOrigin, err := httpx.CrossOrigin(cfg.AllowedOrigins)
	if err != nil {
		return fmt.Errorf("CORS_ALLOWED_ORIGINS: %w", err)
	}
	router.Use(crossOrigin)

	router.GET("/health", handlers.HandleHealth)
	router.GET("/ready", handlers.HandleReadiness(
		handlers.Check{Name: "postgres", Fn: repo.Ping},
		handlers.Check{Name: "rabbitmq", Fn: publisher.Ping},
	))

	v1 := router.Group("/api/v1")
	{
		authGroup := v1.Group("/auth", handlers.BodyLimit(16<<10))
		authGroup.POST("/register", authH.Register)
		authGroup.POST("/login", authH.Login)
		authGroup.POST("/demo", authH.Demo)
		authGroup.POST("/refresh", authH.Refresh)
		authGroup.POST("/logout", authH.Logout)
		authGroup.GET("/me", requireAuth, authH.Me)

		v1.POST("/ingest", handlers.BodyLimit(1<<20), requireAuth, ingest.HandleIngest)
		v1.GET("/events", requireAuth, ingest.HandleGetUserEvents)
		v1.GET("/events/:id", requireAuth, ingest.HandleGetEvent)
	}

	serviceKey, err := auth.NewServiceKey(cfg.InternalSecret)
	if err != nil {
		return fmt.Errorf("INTERNAL_HMAC_SECRET: %w", err)
	}
	// Only the graph engine records decisions: it has checked the conflict against the graph.
	router.POST("/internal/v1/decisions", auth.RequireService(serviceKey, nil),
		handlers.NewDecisionHandler(repo, relay, logger).Record)
	// Same rule for link answers: only the graph engine, which has checked both
	// credentials belong to the caller.
	router.POST("/internal/v1/link-decisions", auth.RequireService(serviceKey, nil),
		handlers.NewLinkDecisionHandler(repo, relay, logger).Record)
	if demoID != "" {
		// Called by the nightly GitHub workflow, which signs with the same secret.
		router.POST("/internal/v1/demo/reset", auth.RequireService(serviceKey, nil),
			handlers.NewDemoResetHandler(repo, repo, relay, demoID, logger).Reset)
	}

	oidcH, err := handlers.NewOIDCHandler(ctx, handlers.OIDCConfig{
		ClientID: cfg.GoogleClientID, ClientSecret: cfg.GoogleClientSecret, RedirectURL: cfg.GoogleRedirectURL,
		FrontendURL: cfg.FrontendURL, SecureCookie: cfg.CookieSecure,
	}, repo, authH, ingest, logger)
	if err != nil {
		logger.Warn("Google sign-in disabled", "reason", err)
	} else {
		router.GET("/auth/oidc/google/login", oidcH.Login)
		router.GET("/auth/oidc/google/callback", oidcH.Callback)
	}
	v1.GET("/auth/providers", authH.Providers(err == nil))

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() {
		logger.Info("ingestion listening", "port", cfg.Port, "env", cfg.AppEnv)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
		close(serveErr)
	}()

	select {
	case <-ctx.Done():
	case err := <-serveErr:
		if err != nil {
			stop()
			<-relayDone
			return fmt.Errorf("http server: %w", err)
		}
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("http shutdown", "error", err)
	}
	<-relayDone
	return nil
}

// connectRedis returns nil helpers (features off) if Redis is not configured or unreachable.
func connectRedis(ctx context.Context, url string, logger *slog.Logger) (handlers.Limiter, handlers.Idempotency, *redis.Client) {
	if url == "" {
		logger.Warn("REDIS_URL not set: rate limiting and idempotency keys are off")
		return nil, nil, nil
	}
	rdb, err := redisx.Connect(ctx, url)
	if err != nil {
		logger.Warn("redis unavailable: rate limiting and idempotency keys are off", "error", err)
		return nil, nil, nil
	}
	return redisx.NewRateLimiter(rdb), redisx.NewIdempotency(rdb, 24*time.Hour), rdb
}

// runReplay re-queues stored events so a wiped Neo4j can be rebuilt from the audit log.
func runReplay(logger *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	userID := fs.String("user", "", "replay only this user's events (default: all users)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if _, err := migrations.Up(cfg.PostgresURL); err != nil {
		return err
	}
	repo, err := repository.NewPostgresRepository(ctx, cfg.PostgresURL)
	if err != nil {
		return err
	}
	defer repo.Close()
	publisher, err := queue.NewRabbitMQPublisher(cfg.RabbitMQURL, logger)
	if err != nil {
		return err
	}
	defer publisher.Close()

	queued, err := repo.EnqueueReplay(ctx, *userID)
	if err != nil {
		return err
	}
	published, err := outbox.NewRelay(repo, publisher.Publish, logger).RunOnce(ctx)
	logger.Info("replay finished", "queued", queued, "published", published)
	if err != nil {
		return fmt.Errorf("replay stopped early (a running server's relay will finish it): %w", err)
	}
	return nil
}
