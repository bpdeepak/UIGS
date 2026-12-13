// Package config loads and validates ingestion service settings.
package config

import (
	"errors"
	"strings"
	"time"

	"github.com/uigs/pkg/envx"
)

// DemoUserID is the seeded demo account (migration 000004).
const DemoUserID = "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"

// Config holds all ingestion settings.
type Config struct {
	AppEnv string
	Port   int

	PostgresURL string
	RabbitMQURL string
	RedisURL    string // optional: without it, rate limits and idempotency keys are off

	JWTSecret string
	// InternalSecret signs calls between our services; must match the graph engine's.
	InternalSecret string
	AccessTTL      time.Duration
	RefreshTTL     time.Duration
	CookieSecure   bool
	// AllowAnonymous treats requests without a token as the demo user. Local
	// development only, until the dashboard has a login page.
	AllowAnonymous bool
	DemoEnabled    bool

	FrontendURL    string
	AllowedOrigins []string

	GoogleClientID     string
	GoogleClientSecret string
	GoogleRedirectURL  string

	IngestPerMinute int

	// TrustedProxies are the only peers whose X-Forwarded-For is believed; empty
	// means the TCP peer is the client, so the header can't fake an IP.
	TrustedProxies []string
	// ClientIPHeader is a header the hosting platform overwrites on every request
	// (e.g. CF-Connecting-IP). Set it only if the platform guarantees that.
	ClientIPHeader string
	// ProxySecret proves a request came through the frontend, whose visitor IP is then believed.
	ProxySecret string
}

// Load reads the environment and rejects unsafe production settings.
func Load() (Config, error) {
	appEnv := envx.AppEnv()
	prod := appEnv == envx.Production

	port, err1 := envx.Int("PORT", 8081)
	perMinute, err2 := envx.Int("INGEST_RATE_PER_MINUTE", 30)
	cookieSecure, err3 := envx.Bool("COOKIE_SECURE", prod)
	anonymous, err4 := envx.Bool("ALLOW_ANONYMOUS_DEV", false)
	demo, err5 := envx.Bool("DEMO_ENABLED", true)
	if err := errors.Join(err1, err2, err3, err4, err5); err != nil {
		return Config{}, err
	}

	frontend := envx.String("FRONTEND_URL", "http://localhost:3000")
	cfg := Config{
		AppEnv:             appEnv,
		Port:               port,
		PostgresURL:        envx.String("POSTGRES_URL", "postgres://uigs_user:uigs_password_2024@localhost:5432/uigs_audit?sslmode=disable"),
		RabbitMQURL:        envx.String("RABBITMQ_URL", "amqp://uigs_rabbit:rabbit_password_2024@localhost:5672/"),
		RedisURL:           envx.String("REDIS_URL", ""),
		JWTSecret:          envx.String("JWT_SECRET", "dev_only_jwt_secret_change_me_0123456789"),
		InternalSecret:     envx.String("INTERNAL_HMAC_SECRET", "dev_only_internal_secret_change_me_0123456789"),
		AccessTTL:          15 * time.Minute,
		RefreshTTL:         30 * 24 * time.Hour,
		CookieSecure:       cookieSecure,
		AllowAnonymous:     anonymous,
		DemoEnabled:        demo,
		FrontendURL:        frontend,
		AllowedOrigins:     splitList(envx.String("CORS_ALLOWED_ORIGINS", frontend)),
		GoogleClientID:     envx.String("GOOGLE_CLIENT_ID", ""),
		GoogleClientSecret: envx.String("GOOGLE_CLIENT_SECRET", ""),
		GoogleRedirectURL:  envx.String("GOOGLE_REDIRECT_URL", "http://localhost:8081/auth/oidc/google/callback"),
		IngestPerMinute:    perMinute,
		TrustedProxies:     splitList(envx.String("TRUSTED_PROXIES", "")),
		ClientIPHeader:     envx.String("CLIENT_IP_HEADER", ""),
		ProxySecret:        envx.String("PROXY_SECRET", ""),
	}
	return cfg, cfg.validate()
}

func (c Config) validate() error {
	if c.AppEnv != envx.Production {
		return nil
	}
	urls := map[string]string{"POSTGRES_URL": c.PostgresURL, "RABBITMQ_URL": c.RabbitMQURL, "FRONTEND_URL": c.FrontendURL}
	if c.RedisURL != "" {
		urls["REDIS_URL"] = c.RedisURL
	}
	secrets := map[string]string{"JWT_SECRET": c.JWTSecret, "INTERNAL_HMAC_SECRET": c.InternalSecret}
	if c.ProxySecret != "" {
		secrets["PROXY_SECRET"] = c.ProxySecret
	}
	var errs []error
	if err := envx.ValidateProduction(c.AppEnv, secrets, urls); err != nil {
		errs = append(errs, err)
	}
	if c.AllowAnonymous {
		errs = append(errs, errors.New("ALLOW_ANONYMOUS_DEV must be false in production"))
	}
	if !c.CookieSecure {
		errs = append(errs, errors.New("COOKIE_SECURE must be true in production"))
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
