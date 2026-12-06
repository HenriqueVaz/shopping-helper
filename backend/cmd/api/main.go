// Command api serves the shopping-helper JSON API and web UI.
//
// Environment:
//
//	DATABASE_URL    postgres connection string (required)
//	PORT            listen port (default 8080)
//	MIGRATIONS_DIR  directory with *.sql migrations (default ../db/migrations, or db/migrations)
//	WEB_DIR         directory with the static web UI (default ../web, or web)
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/postgres"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/httpapi"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	db, err := postgres.Open(ctx, dbURL)
	if err != nil {
		return err
	}
	defer db.Close()

	if err := db.Migrate(ctx, firstDir(os.Getenv("MIGRATIONS_DIR"), "../db/migrations", "db/migrations")); err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              ":" + envOr("PORT", "8080"),
		Handler:           (&httpapi.Server{App: app.NewShopping(db, db), WebDir: firstDir(os.Getenv("WEB_DIR"), "../web", "web"), Log: log}).Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	log.Info("listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func firstDir(candidates ...string) string {
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return ""
}
