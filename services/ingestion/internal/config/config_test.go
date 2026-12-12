package config

import (
	"strings"
	"testing"
)

func setProdEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "production")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("INTERNAL_HMAC_SECRET", "fedcba9876543210fedcba9876543210")
	t.Setenv("POSTGRES_URL", "postgres://u:p@ep-x.neon.tech/db?sslmode=require")
	t.Setenv("RABBITMQ_URL", "amqps://u:p@x.cloudamqp.com/v")
	t.Setenv("FRONTEND_URL", "https://uigs.vercel.app")
}

func TestLoad_ProductionHappyPath(t *testing.T) {
	setProdEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.CookieSecure {
		t.Error("cookies should default to Secure in production")
	}
	if len(cfg.AllowedOrigins) != 1 || cfg.AllowedOrigins[0] != "https://uigs.vercel.app" {
		t.Errorf("origins default to the frontend URL, got %v", cfg.AllowedOrigins)
	}
}

func TestLoad_ProductionRejectsUnsafeSettings(t *testing.T) {
	tests := []struct {
		name, key, value, want string
	}{
		{"anonymous fallback", "ALLOW_ANONYMOUS_DEV", "true", "ALLOW_ANONYMOUS_DEV"},
		{"insecure cookies", "COOKIE_SECURE", "false", "COOKIE_SECURE"},
		{"wildcard cors", "CORS_ALLOWED_ORIGINS", "*", "CORS_ALLOWED_ORIGINS"},
		{"default jwt secret", "JWT_SECRET", "dev_only_jwt_secret_change_me_0123456789", "JWT_SECRET"},
		{"default internal secret", "INTERNAL_HMAC_SECRET", "", "INTERNAL_HMAC_SECRET"},
		{"plaintext broker", "RABBITMQ_URL", "amqp://u:p@broker.example.com/", "RABBITMQ_URL"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setProdEnv(t)
			t.Setenv(tc.key, tc.value)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want mention of %s", err, tc.want)
			}
		})
	}
}

func TestLoad_DevelopmentDefaultsWork(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	if _, err := Load(); err != nil {
		t.Fatalf("dev defaults rejected: %v", err)
	}
}

func TestLoad_UnsetAppEnvFailsClosed(t *testing.T) {
	t.Setenv("APP_ENV", "")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "JWT_SECRET") {
		t.Fatalf("err = %v; an unset APP_ENV must mean production and reject the dev JWT secret", err)
	}
}
