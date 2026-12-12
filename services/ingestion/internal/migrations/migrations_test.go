package migrations

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
)

// scratchDB creates an empty database on TEST_POSTGRES_URL's server and returns its URL.
func scratchDB(t *testing.T) string {
	t.Helper()
	admin := os.Getenv("TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set TEST_POSTGRES_URL to a Postgres the test may create databases on")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("connecting: %v", err)
	}
	t.Cleanup(func() { conn.Close(ctx) })

	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	name := "migrations_test_" + hex.EncodeToString(b)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("creating %s: %v", name, err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("dropping %s: %v", name, err)
		}
	})

	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

func latestVersion(t *testing.T) uint {
	t.Helper()
	entries, err := files.ReadDir("sql")
	if err != nil {
		t.Fatal(err)
	}
	var latest uint
	for _, e := range entries {
		var v uint
		if _, err := fmt.Sscanf(e.Name(), "%d_", &v); err == nil && v > latest {
			latest = v
		}
	}
	return latest
}

func TestUp_ConcurrentInstancesMigrateOnce(t *testing.T) {
	dbURL := scratchDB(t)
	want := latestVersion(t)

	const instances = 4
	var wg sync.WaitGroup
	errs := make([]error, instances)
	versions := make([]uint, instances)
	for i := range instances {
		wg.Go(func() { versions[i], errs[i] = Up(dbURL) })
	}
	wg.Wait()

	for i := range instances {
		if errs[i] != nil {
			t.Errorf("instance %d: %v", i, errs[i])
		} else if versions[i] != want {
			t.Errorf("instance %d: version %d, want %d", i, versions[i], want)
		}
	}
}

func TestUp_DownThenUpAgain(t *testing.T) {
	dbURL := scratchDB(t)
	if _, err := Up(dbURL); err != nil {
		t.Fatalf("first up: %v", err)
	}
	if err := downAll(dbURL); err != nil {
		t.Fatalf("down: %v", err)
	}
	if v, err := Up(dbURL); err != nil || v != latestVersion(t) {
		t.Fatalf("up after down: version %d, err %v", v, err)
	}
}

func downAll(dbURL string) error {
	src, err := iofs.New(files, "sql")
	if err != nil {
		return err
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, toPgx5URL(dbURL))
	if err != nil {
		return err
	}
	defer m.Close()
	if err := m.Down(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return err
	}
	return nil
}
