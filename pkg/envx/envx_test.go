package envx

import (
	"strings"
	"testing"
)

const strongSecret = "0123456789abcdef0123456789abcdef"

func TestValidateProduction(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		secrets map[string]string
		urls    map[string]string
		wantErr []string // substrings; empty means no error
	}{
		{
			name:    "development allows anything",
			env:     "development",
			secrets: map[string]string{"JWT_SECRET": "default_jwt_secret_change_me"},
			urls:    map[string]string{"RABBITMQ_URL": "amqp://localhost:5672/"},
		},
		{
			name:    "production with managed TLS services",
			env:     Production,
			secrets: map[string]string{"JWT_SECRET": strongSecret},
			urls: map[string]string{
				"POSTGRES_URL": "postgres://u:p@ep-x.neon.tech/db?sslmode=require",
				"RABBITMQ_URL": "amqps://u:p@x.cloudamqp.com/vhost",
				"NEO4J_URI":    "neo4j+s://abc.databases.neo4j.io",
				"REDIS_URL":    "rediss://default:p@x.upstash.io:6379",
			},
		},
		{
			name:    "default or short secret rejected",
			env:     Production,
			secrets: map[string]string{"JWT_SECRET": "default_jwt_secret_change_me_padded_out_long", "HMAC": "short"},
			wantErr: []string{"JWT_SECRET must be", "HMAC must be"},
		},
		{
			name: "plaintext and localhost rejected",
			env:  Production,
			urls: map[string]string{
				"RABBITMQ_URL": "amqp://u:p@broker.example.com/",
				"POSTGRES_URL": "postgres://u:p@db.example.com/db?sslmode=disable",
				"NEO4J_URI":    "neo4j+s://localhost:7687",
			},
			wantErr: []string{"RABBITMQ_URL uses \"amqp\"", "POSTGRES_URL must set sslmode", "NEO4J_URI points at localhost"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateProduction(tc.env, tc.secrets, tc.urls)
			if len(tc.wantErr) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("want error, got nil")
			}
			for _, s := range tc.wantErr {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("error %q missing %q", err, s)
				}
			}
		})
	}
}

func TestAppEnv_FailsClosed(t *testing.T) {
	tests := map[string]string{
		"development": "development", " Test ": "test", "": Production,
		"prod": Production, "staging": Production, "production": Production,
	}
	for in, want := range tests {
		t.Setenv("APP_ENV", in)
		if got := AppEnv(); got != want {
			t.Errorf("AppEnv() with %q = %q, want %q", in, got, want)
		}
	}
}

func TestFloat(t *testing.T) {
	t.Setenv("LINK_THRESHOLD", "")
	if got, err := Float("LINK_THRESHOLD", 0.6); err != nil || got != 0.6 {
		t.Errorf("unset = %v, %v; want the fallback", got, err)
	}
	t.Setenv("LINK_THRESHOLD", "0.75")
	if got, err := Float("LINK_THRESHOLD", 0.6); err != nil || got != 0.75 {
		t.Errorf("set = %v, %v; want 0.75", got, err)
	}
	t.Setenv("LINK_THRESHOLD", "high")
	if _, err := Float("LINK_THRESHOLD", 0.6); err == nil || !strings.Contains(err.Error(), "must be a number") {
		t.Errorf("error = %v, want a readable message naming the variable", err)
	}
}
