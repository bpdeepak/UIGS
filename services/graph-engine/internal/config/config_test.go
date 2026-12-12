package config

import (
	"strings"
	"testing"
)

func setProdEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "production")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("NEO4J_URI", "neo4j+s://abcd1234.databases.neo4j.io")
	t.Setenv("RABBITMQ_URL", "amqps://u:p@x.cloudamqp.com/v")
	t.Setenv("REDIS_URL", "rediss://default:p@x.upstash.io:6379")
	t.Setenv("FRONTEND_URL", "https://uigs.vercel.app")
	t.Setenv("INGESTION_INTERNAL_URL", "https://uigs-ingestion.onrender.com")
	t.Setenv("INTERNAL_HMAC_SECRET", "fedcba9876543210fedcba9876543210")
}

func TestLoad_ProductionHappyPath(t *testing.T) {
	setProdEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.PlaygroundEnabled {
		t.Error("playground should default off in production")
	}
	if len(cfg.AllowedOrigins) != 1 || cfg.AllowedOrigins[0] != "https://uigs.vercel.app" {
		t.Errorf("origins default to the frontend URL, got %v", cfg.AllowedOrigins)
	}
}

func TestLoad_ProductionRejectsUnsafeSettings(t *testing.T) {
	tests := []struct{ name, key, value string }{
		{"anonymous fallback", "ALLOW_ANONYMOUS_DEV", "true"},
		{"manual queue drain", "MANUAL_PROCESSING", "true"},
		{"wildcard cors", "CORS_ALLOWED_ORIGINS", "*"},
		{"short jwt secret", "JWT_SECRET", "short"},
		{"plaintext bolt", "NEO4J_URI", "bolt://abcd.databases.neo4j.io"},
		{"plaintext redis", "REDIS_URL", "redis://x.upstash.io:6379"},
		{"no ingestion url", "INGESTION_INTERNAL_URL", ""},
		{"plaintext ingestion url", "INGESTION_INTERNAL_URL", "http://uigs-ingestion.onrender.com"},
		{"default internal secret", "INTERNAL_HMAC_SECRET", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setProdEnv(t)
			t.Setenv(tc.key, tc.value)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Errorf("err = %v, want mention of %s", err, tc.key)
			}
		})
	}
}

func TestLoad_DevelopmentDefaultsWork(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("dev defaults rejected: %v", err)
	}
	if !cfg.PlaygroundEnabled {
		t.Error("playground should default on in development")
	}
}

func TestLoad_UnsetAppEnvFailsClosed(t *testing.T) {
	t.Setenv("APP_ENV", "")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "JWT_SECRET") {
		t.Fatalf("err = %v; an unset APP_ENV must mean production and reject the dev JWT secret", err)
	}
}
