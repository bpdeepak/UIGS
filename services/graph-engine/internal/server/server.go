// Package server builds the graph engine's HTTP router.
package server

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/extension"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/99designs/gqlgen/graphql/playground"
	"github.com/gin-gonic/gin"
	"github.com/uigs/graph-engine/internal/gql"
	"github.com/uigs/graph-engine/internal/live"
	"github.com/uigs/pkg/auth"
	"github.com/uigs/pkg/httpx"
)

// Options configure the router.
type Options struct {
	Tokens         *auth.Tokens
	Auth           auth.Options
	AllowedOrigins []string
	Playground     bool
	Live           *live.Hub // nil turns off GET /events
}

// revealPrivate carries the dashboard's "show private details" choice into the
// request context. It is a header rather than a GraphQL argument so a client cannot
// widen it by accident: it only ever says "the user turned the switch on".
func revealPrivate() gin.HandlerFunc {
	return func(c *gin.Context) {
		reveal := strings.EqualFold(c.GetHeader("X-Reveal-Private"), "true")
		c.Request = c.Request.WithContext(auth.WithRevealPrivate(c.Request.Context(), reveal))
		c.Next()
	}
}

// NewRouter exposes /graphql plus the health, readiness and manual-processing endpoints.
func NewRouter(res *gql.Resolver, opts Options, logger *slog.Logger) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	// Trust no proxy: ClientIP in logs is the TCP peer, not a client-chosen header.
	if err := r.SetTrustedProxies(nil); err != nil {
		logger.Error("disabling proxy trust", "error", err)
	}
	r.Use(httpx.Recovery(logger), httpx.Logger(logger), httpx.NoStore(), httpx.CORS(opts.AllowedOrigins))
	requireAuth := auth.Require(opts.Tokens, opts.Auth)

	gqlServer := handler.New(gql.NewExecutableSchema(gql.Config{Resolvers: res}))
	gqlServer.AddTransport(transport.GET{})
	gqlServer.AddTransport(transport.POST{})
	gqlServer.Use(extension.Introspection{})

	// Preflights never reach requireAuth: the CORS middleware answers OPTIONS first.
	r.GET("/graphql", requireAuth, revealPrivate(), gin.WrapH(gqlServer))
	r.POST("/graphql", requireAuth, revealPrivate(), gin.WrapH(gqlServer))
	if opts.Live != nil {
		r.GET("/events", requireAuth, live.Stream(opts.Live, live.StreamOptions{Heartbeat: 20 * time.Second, MaxAge: 10 * time.Minute}))
	}
	if opts.Playground {
		r.GET("/playground", gin.WrapH(playground.Handler("UIGS Graph Engine", "/graphql")))
	}

	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status": "healthy", "service": "graph-engine", "version": "2.0.0",
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		})
	})

	r.GET("/ready", func(c *gin.Context) {
		neoReady := res.Store.Ping(c.Request.Context()) == nil
		rabbitReady := res.Queue.Connected()
		status := http.StatusOK
		if !neoReady || !rabbitReady {
			status = http.StatusServiceUnavailable
		}
		c.JSON(status, gin.H{"ready": neoReady && rabbitReady, "neo4j": readiness(neoReady), "rabbitmq": readiness(rabbitReady)})
	})

	// Dev helper for `make process`; production config keeps it off.
	if res.ManualProcessing {
		r.POST("/process", requireAuth, func(c *gin.Context) {
			n, err := res.Queue.Drain(c.Request.Context(), 100)
			if err != nil {
				c.JSON(http.StatusBadGateway, gin.H{"success": false, "messages_processed": n, "error": err.Error()})
				return
			}
			c.JSON(http.StatusOK, gin.H{"success": true, "messages_processed": n})
		})
	}

	return r
}

func readiness(ok bool) string {
	if ok {
		return "ready"
	}
	return "not_ready"
}
