// Package envx reads environment settings and guards production against unsafe ones.
package envx

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Production is the APP_ENV value that turns on the safety checks.
const Production = "production"

// AppEnv reads APP_ENV. Only "development" and "test" skip the production
// checks; unset or unknown values count as production, so a forgotten variable
// on a server fails closed instead of running with built-in dev secrets.
func AppEnv() string {
	switch v := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV"))); v {
	case "development", "test":
		return v
	default:
		return Production
	}
}

// String returns the variable or a fallback when unset or empty.
func String(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// Int returns the variable parsed as an int, or a fallback when unset.
func Int(key string, fallback int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer, got %q", key, v)
	}
	return n, nil
}

// Float returns the variable parsed as a float, or a fallback when unset.
func Float(key string, fallback float64) (float64, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, fmt.Errorf("%s must be a number, got %q", key, v)
	}
	return f, nil
}

// Bool returns the variable parsed as a bool, or a fallback when unset.
func Bool(key string, fallback bool) (bool, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s must be true/false, got %q", key, v)
	}
	return b, nil
}

// secureSchemes are the URL schemes that imply TLS.
var secureSchemes = map[string]bool{
	"https": true, "rediss": true, "amqps": true, "neo4j+s": true, "bolt+s": true,
}

// ValidateProduction returns one error listing every unsafe setting, or nil.
// Outside production it always returns nil so local defaults keep working.
// secrets maps env var name → value; urls maps env var name → connection URL.
func ValidateProduction(appEnv string, secrets, urls map[string]string) error {
	if appEnv != Production {
		return nil
	}
	var problems []string
	for name, v := range secrets {
		if len(v) < 32 || strings.Contains(strings.ToLower(v), "change_me") {
			problems = append(problems, name+" must be a random value of at least 32 characters")
		}
	}
	for name, raw := range urls {
		if p := checkURL(raw); p != "" {
			problems = append(problems, name+" "+p)
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems) // map order is random; stable output reads better in logs
	return errors.New("unsafe production config: " + strings.Join(problems, "; "))
}

func checkURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "is not a valid URL"
	}
	host := u.Hostname()
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return "points at localhost"
	}
	switch u.Scheme {
	case "postgres", "postgresql":
		mode := u.Query().Get("sslmode")
		if mode != "require" && mode != "verify-ca" && mode != "verify-full" {
			return "must set sslmode=require (or stricter)"
		}
	default:
		if !secureSchemes[u.Scheme] {
			return fmt.Sprintf("uses %q; use a TLS scheme (https, rediss, amqps, neo4j+s)", u.Scheme)
		}
	}
	return ""
}
