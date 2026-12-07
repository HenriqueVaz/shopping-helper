// Package pgtest gives each integration test its own freshly migrated Postgres database, so test
// packages can run in parallel against one server. Tests are skipped when DATABASE_URL is unset.
package pgtest

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/postgres"
	"github.com/jackc/pgx/v5"
)

var (
	once     sync.Once
	template string
	setupErr error
	counter  atomic.Int64
)

// MigrationsDir is the repository's db/migrations folder.
func MigrationsDir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "..", "db", "migrations")
}

// URL returns the server URL from DATABASE_URL, or skips the test.
func URL(t testing.TB) string {
	t.Helper()
	u := os.Getenv("DATABASE_URL")
	if u == "" {
		t.Skip("DATABASE_URL not set")
	}
	return u
}

// DB returns a new, migrated, empty database that is dropped when the test ends.
func DB(t testing.TB) *postgres.DB {
	t.Helper()
	db, err := postgres.Open(context.Background(), NewURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

// NewURL creates a new, migrated, empty database and returns its URL. It is dropped when the
// test ends.
func NewURL(t testing.TB) string {
	t.Helper()
	base := URL(t)
	ctx := context.Background()
	once.Do(func() { template, setupErr = makeTemplate(ctx, base) })
	if setupErr != nil {
		t.Fatalf("template database: %v", setupErr)
	}
	name := fmt.Sprintf("%s_%d", template, counter.Add(1))
	if err := admin(ctx, base, fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s", name, template)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin(ctx, base, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)") })
	return withDB(base, name)
}

// Main runs the package's tests, then drops the template database. Call it from TestMain.
func Main(m *testing.M) int {
	code := m.Run()
	if template != "" {
		_ = admin(context.Background(), os.Getenv("DATABASE_URL"), "DROP DATABASE IF EXISTS "+template+" WITH (FORCE)")
	}
	return code
}

// Exec runs SQL on the test database or fails the test.
func Exec(t testing.TB, db *postgres.DB, sql string, args ...any) {
	t.Helper()
	if _, err := db.Pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
}

func makeTemplate(ctx context.Context, base string) (string, error) {
	name := fmt.Sprintf("shopping_test_%d", os.Getpid())
	if err := admin(ctx, base, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
		return "", err
	}
	if err := admin(ctx, base, "CREATE DATABASE "+name); err != nil {
		return "", err
	}
	db, err := postgres.Open(ctx, withDB(base, name))
	if err != nil {
		return "", err
	}
	defer db.Close()
	return name, db.Migrate(ctx, MigrationsDir())
}

func admin(ctx context.Context, base, sql string) error {
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, sql)
	return err
}

func withDB(base, name string) string {
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" {
		// key=value DSN
		return strings.TrimSpace(base + " dbname=" + name)
	}
	u.Path = "/" + name
	return u.String()
}
