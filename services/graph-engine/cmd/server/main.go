// Command server runs the UIGS graph engine: queue consumer plus GraphQL API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/uigs/graph-engine/internal/assistant"
	"github.com/uigs/graph-engine/internal/cache"
	"github.com/uigs/graph-engine/internal/config"
	"github.com/uigs/graph-engine/internal/consumer"
	"github.com/uigs/graph-engine/internal/decisions"
	"github.com/uigs/graph-engine/internal/expiry"
	"github.com/uigs/graph-engine/internal/gql"
	"github.com/uigs/graph-engine/internal/graph"
	"github.com/uigs/graph-engine/internal/intelclient"
	"github.com/uigs/graph-engine/internal/links"
	"github.com/uigs/graph-engine/internal/live"
	"github.com/uigs/graph-engine/internal/server"
	"github.com/uigs/pkg/auth"
	"github.com/uigs/pkg/redisx"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("graph engine exited", "error", err)
		os.Exit(1)
	}
}

// maxStreamsPerUser allows a few tabs per account.
const maxStreamsPerUser = 8

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// Only Verify is used here; the TTL matters to ingestion, which issues tokens.
	tokens, err := auth.NewTokens(cfg.JWTSecret, 15*time.Minute)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := connectNeo4j(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer func() {
		if err := store.Close(context.Background()); err != nil {
			logger.Error("closing neo4j", "error", err)
		}
	}()
	if err := store.EnsureSchema(ctx); err != nil {
		return err
	}

	var (
		workers  sync.WaitGroup
		hooks    graph.Hooks
		hub      = live.NewHub(maxStreamsPerUser)
		resolver = &gql.Resolver{Store: store, ManualProcessing: cfg.ManualProcessing, Logger: logger, Notify: hub.Notify}
		linkSvc  *links.Service
		askSvc   *assistant.Service
	)
	hooks.GraphChanged = func(_ context.Context, userID string) { hub.Notify(userID) }

	var recorder *decisions.Client
	if cfg.IngestionURL == "" {
		logger.Warn("INGESTION_INTERNAL_URL not set: conflict resolutions are kept in Neo4j only and lost on a graph rebuild")
	} else {
		recorder, err = decisions.NewClient(cfg.IngestionURL, cfg.InternalSecret)
		if err != nil {
			return fmt.Errorf("decision recorder: %w", err)
		}
		resolver.Decisions = recorder
	}

	// The scorer and the assistant live in the Python service. Without its URL both
	// features are off and everything else works as before.
	var (
		scorer   links.Scorer
		asker    assistant.Client
		identity assistant.Identity
	)
	if cfg.IntelligenceURL == "" {
		logger.Warn("INTELLIGENCE_URL not set: link suggestions and the assistant are off")
	} else {
		intel, err := intelclient.NewClient(cfg.IntelligenceURL, cfg.InternalSecret)
		if err != nil {
			return fmt.Errorf("intelligence client: %w", err)
		}
		scorer, asker, identity = intel, intel, intel
	}
	// A recorded decision is what makes an answer survive a graph rebuild, so the
	// same client serves both: conflict resolutions and link answers.
	var labels links.LabelRecorder
	if recorder != nil {
		labels = recorder
	}
	linkSvc = links.New(store, scorer, labels, nil, links.Config{
		Threshold: cfg.LinkThreshold, MaxPairs: cfg.LinkMaxPairs,
	}, logger)
	askSvc = assistant.New(store, asker, nil, nil, assistant.Config{
		DailyQuota:     cfg.AssistantQuota,
		DemoUserID:     config.DemoUserID,
		DemoDailyQuota: cfg.AssistantDemoQuota,
	}, logger).WithIdentity(identity)
	resolver.Links = linkSvc
	resolver.Assistant = askSvc

	if rdb := connectRedis(ctx, cfg.RedisURL, logger); rdb != nil {
		defer rdb.Close()
		graphCache := cache.New(rdb, time.Minute, logger)
		resolver.Cache = graphCache
		// The suggestion list and the assistant's answers belong to the graph that
		// produced them, so a graph change drops them too.
		linkSvc = links.New(store, scorer, labels, links.NewRedisCache(rdb, links.CacheTTL, logger), links.Config{
			Threshold: cfg.LinkThreshold, MaxPairs: cfg.LinkMaxPairs,
		}, logger).WithInvalidator(graphCache)
		resolver.Links = linkSvc
		changed := func(ctx context.Context, userID string) {
			graphCache.Invalidate(ctx, userID)
			linkSvc.Invalidate(ctx, userID)
			hub.Notify(userID)
		}
		scheduler := expiry.New(rdb, store, changed, logger)
		hooks.GraphChanged = changed
		// The demo graph is rebuilt every night; its shared question budget has to
		// start again with it, or the first visitor of the day is told it is spent.
		budget := assistant.NewRedisBudget(rdb)
		askSvc = assistant.New(store, asker, budget, assistant.NewRedisCache(rdb, logger),
			assistant.Config{
				DailyQuota:     cfg.AssistantQuota,
				DemoUserID:     config.DemoUserID,
				DemoDailyQuota: cfg.AssistantDemoQuota,
			}, logger).WithIdentity(identity)
		resolver.Assistant = askSvc
		hooks.GraphReset = func(ctx context.Context, userID string) {
			if err := budget.Reset(ctx, userID); err != nil {
				logger.Warn("assistant quota not reset with the graph", "user_id", userID, "error", err)
			}
		}
		hooks.CredentialStored = func(ctx context.Context, userID, credentialID, expirationDate string) {
			if err := scheduler.Schedule(ctx, userID, credentialID, expirationDate); err != nil {
				logger.Warn("credential not scheduled for expiry", "credential_id", credentialID, "error", err)
			}
		}
		workers.Go(func() { scheduler.Run(ctx) })
	}

	cons := consumer.New(
		consumer.Config{URL: cfg.RabbitMQURL, MaxRetries: cfg.MaxRetries},
		graph.NewProcessor(store, hooks, logger),
		func(err error) bool { return errors.Is(err, graph.ErrInvalidEvent) },
		logger,
	)
	resolver.Queue = cons
	workers.Go(func() {
		if err := cons.Run(ctx); err != nil {
			logger.Error("consumer stopped", "error", err)
		}
	})

	authOpts := auth.Options{}
	if cfg.AllowAnonymous {
		authOpts.AnonymousUserID = config.DemoUserID
		logger.Warn("ALLOW_ANONYMOUS_DEV is on: requests without a token act as the demo user")
	}
	srv := &http.Server{
		Addr: fmt.Sprintf(":%d", cfg.Port),
		Handler: server.NewRouter(resolver, server.Options{
			Tokens: tokens, Auth: authOpts, Live: hub, AllowedOrigins: cfg.AllowedOrigins, Playground: cfg.PlaygroundEnabled,
		}, logger),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("graph engine listening", "port", cfg.Port, "env", cfg.AppEnv, "graphql", "/graphql")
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
			workers.Wait()
			return fmt.Errorf("http server: %w", err)
		}
	}

	logger.Info("stopping")
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(stopCtx); err != nil {
		logger.Error("http server stop", "error", err)
	}
	workers.Wait()
	return nil
}

// connectRedis returns nil (cache and expiry off) if Redis is not configured or unreachable.
func connectRedis(ctx context.Context, url string, logger *slog.Logger) *redis.Client {
	if url == "" {
		logger.Warn("REDIS_URL not set: graph cache and credential expiry are off")
		return nil
	}
	rdb, err := redisx.Connect(ctx, url)
	if err != nil {
		logger.Warn("redis unavailable: graph cache and credential expiry are off", "error", err)
		return nil
	}
	return rdb
}

// connectNeo4j retries because Neo4j's HTTP healthcheck can pass before Bolt accepts connections.
func connectNeo4j(ctx context.Context, cfg config.Config, logger *slog.Logger) (*graph.Store, error) {
	var lastErr error
	for attempt := 1; attempt <= 10; attempt++ {
		store, err := graph.NewStore(ctx, cfg.Neo4jURI, cfg.Neo4jUser, cfg.Neo4jPassword)
		if err == nil {
			return store, nil
		}
		lastErr = err
		logger.Warn("neo4j not ready", "attempt", attempt, "error", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return nil, lastErr
}
