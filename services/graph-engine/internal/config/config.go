// Package config loads and validates graph-engine settings.
package config

import (
	"errors"
	"strings"

	"github.com/uigs/pkg/envx"
)

// DemoUserID is the seeded demo account; anonymous dev requests act as it.
const DemoUserID = "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"

// Config holds runtime settings.
type Config struct {
	AppEnv string
	Port   int

	Neo4jURI      string
	Neo4jUser     string
	Neo4jPassword string
	RabbitMQURL   string
	RedisURL      string // optional: without it the graph cache and expiry scheduler are off

	JWTSecret string // must match ingestion's, which issues the tokens
	// IngestionURL is where decisions are recorded; empty (local only) keeps them in Neo4j alone.
	IngestionURL      string
	InternalSecret    string // signs calls to ingestion; must match ingestion's
	AllowAnonymous    bool
	AllowedOrigins    []string
	PlaygroundEnabled bool
	// ManualProcessing exposes processPendingEvents and /process (dev helpers).
	ManualProcessing bool

	MaxRetries int
}

// Load reads the environment and rejects unsafe production settings.
func Load() (Config, error) {
	appEnv := envx.AppEnv()
	prod := appEnv == envx.Production

	port, err1 := envx.Int("PORT", 8082)
	retries, err2 := envx.Int("CONSUMER_MAX_RETRIES", 3)
	anonymous, err3 := envx.Bool("ALLOW_ANONYMOUS_DEV", false)
	playground, err4 := envx.Bool("GRAPHQL_PLAYGROUND", !prod)
	manual, err5 := envx.Bool("MANUAL_PROCESSING", !prod)
	if err := errors.Join(err1, err2, err3, err4, err5); err != nil {
		return Config{}, err
	}

	cfg := Config{
		AppEnv:            appEnv,
		Port:              port,
		Neo4jURI:          envx.String("NEO4J_URI", "bolt://localhost:7687"),
		Neo4jUser:         envx.String("NEO4J_USER", "neo4j"),
		Neo4jPassword:     envx.String("NEO4J_PASSWORD", "neo4j_password_2024"),
		RabbitMQURL:       envx.String("RABBITMQ_URL", "amqp://uigs_rabbit:rabbit_password_2024@localhost:5672/"),
		RedisURL:          envx.String("REDIS_URL", ""),
		JWTSecret:         envx.String("JWT_SECRET", "dev_only_jwt_secret_change_me_0123456789"),
		IngestionURL:      envx.String("INGESTION_INTERNAL_URL", ""),
		InternalSecret:    envx.String("INTERNAL_HMAC_SECRET", "dev_only_internal_secret_change_me_0123456789"),
		AllowAnonymous:    anonymous,
		AllowedOrigins:    splitList(envx.String("CORS_ALLOWED_ORIGINS", envx.String("FRONTEND_URL", "http://localhost:3000"))),
		PlaygroundEnabled: playground,
		ManualProcessing:  manual,
		MaxRetries:        retries,
	}
	return cfg, cfg.validate()
}

func (c Config) validate() error {
	if c.AppEnv != envx.Production {
		return nil
	}
	urls := map[string]string{"NEO4J_URI": c.Neo4jURI, "RABBITMQ_URL": c.RabbitMQURL, "INGESTION_INTERNAL_URL": c.IngestionURL}
	if c.RedisURL != "" {
		urls["REDIS_URL"] = c.RedisURL
	}
	var errs []error
	if err := envx.ValidateProduction(c.AppEnv, map[string]string{"JWT_SECRET": c.JWTSecret, "INTERNAL_HMAC_SECRET": c.InternalSecret}, urls); err != nil {
		errs = append(errs, err)
	}
	if c.ManualProcessing {
		// Draining the shared queue is not scoped to one user, so no user may trigger it in production.
		errs = append(errs, errors.New("MANUAL_PROCESSING must be false in production"))
	}
	if c.AllowAnonymous {
		errs = append(errs, errors.New("ALLOW_ANONYMOUS_DEV must be false in production"))
	}
	for _, o := range c.AllowedOrigins {
		if o == "*" {
			errs = append(errs, errors.New("CORS_ALLOWED_ORIGINS must list origins, not *"))
		}
	}
	return errors.Join(errs...)
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
